package main

import (
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/enbility/eebus-go/api"
	"github.com/enbility/eebus-go/features/client"
	"github.com/enbility/eebus-go/service"
	eglpc "github.com/enbility/eebus-go/usecases/eg/lpc"
	shipapi "github.com/enbility/ship-go/api"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"
)

const (
	// Right after connecting, poll quickly until the first values arrive;
	// detailed discovery of the remote entities takes a few seconds.
	initialPollEvery = 15 * time.Second
	tickEvery        = 15 * time.Second
	statsEvery       = time.Hour
	// After the one in-process reconnect, wait this long for data before
	// exiting so the Supervisor restarts the add-on.
	exitAfterReconnect = 10 * time.Minute
)

type pendingValue struct {
	value      float64
	valueState string
	source     string
	at         time.Time
}

// Bridge connects one EEBUS device to MQTT.
type Bridge struct {
	cfg   Config
	svc   *service.Service
	local spineapi.EntityLocalInterface

	mu               sync.Mutex
	ski              string
	device           DeviceInfo
	pub              *Publisher
	connected        bool
	connectedAt      time.Time
	lastData         time.Time
	lastPoll         time.Time
	reconnectTried   bool
	started          time.Time
	lastRejectLog    time.Time
	lpc              *eglpc.LPC
	lpcState         LPCState
	lpcChecked       bool
	lpcLimitSet      bool    // the limit value was set from Home Assistant in this run
	lpcWant          float64 // last limit value asked for from Home Assistant
	lpcLeftoverDone  bool
	lpcWantActive    bool      // the user switched the limit on
	lpcWantUntil     time.Time // when that ends by itself
	lpcLastWrite     time.Time
	lpcDrops         int
	lpcLeftoverTries int
	hvac             *hvac
	hvacSummary      string
	operatingState   string
	grid             *grid
	// counters for the hourly "still alive" log line
	statValues, statPushed int
	statSince              time.Time
	descs                  map[string]Description               // "<address>/<id>"
	pending                map[string]pendingValue              // values that arrived before their description
	measures               map[string]*Measurement              // "<address>/<id>"
	descAsked              map[string]time.Time                 // "<address>" -> last description request
	candidates             map[string]shipapi.RemoteMdnsService // discovered devices, by SKI
}

func NewBridge(cfg Config) *Bridge {
	return &Bridge{
		cfg:        cfg,
		started:    time.Now(),
		ski:        cfg.DeviceSKI,
		device:     DeviceInfo{SKI: cfg.DeviceSKI},
		descs:      map[string]Description{},
		pending:    map[string]pendingValue{},
		measures:   map[string]*Measurement{},
		descAsked:  map[string]time.Time{},
		candidates: map[string]shipapi.RemoteMdnsService{},
	}
}

func entityAddress(e spineapi.EntityRemoteInterface) string {
	if e == nil || e.Address() == nil {
		return ""
	}
	parts := make([]string, 0, len(e.Address().Entity))
	for _, a := range e.Address().Entity {
		parts = append(parts, fmt.Sprint(uint(a)))
	}
	return strings.Join(parts, ":")
}

// useSKI fixes the device we talk to and brings up MQTT for it.
func (b *Bridge) useSKI(ski string) {
	b.mu.Lock()
	if b.pub != nil {
		b.mu.Unlock()
		return
	}
	b.ski = ski
	b.device.SKI = ski
	if c, ok := b.candidates[ski]; ok {
		b.device.Brand, b.device.Model, b.device.Name = c.Brand, c.Model, c.Name
	}
	b.pub = NewPublisher(b.cfg, b.device, b)
	pub := b.pub
	b.mu.Unlock()

	log.Printf("Using EEBUS device %s (%s)", ski, b.device.displayName())
	if b.cfg.DeviceSKI == "" {
		// Picked automatically: keep this device from now on (see pin.go).
		if err := savePinnedSKI(b.cfg.DataDir, ski); err != nil {
			log.Printf("Could not remember device %s: %v", ski, err)
		} else {
			log.Printf("Remembered device %s; other EEBUS devices are ignored from now on", ski)
		}
	}
	broker := fmt.Sprintf("%s:%d", b.cfg.MQTTHost, b.cfg.MQTTPort)
	log.Printf("MQTT broker: %s (user %q)", broker, b.cfg.MQTTUsername)
	pub.Connect(broker)
	b.svc.RegisterRemoteService(b.identity())
}

func (b *Bridge) publisher() *Publisher {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pub
}

// ---- SPINE events ----

func (b *Bridge) HandleEvent(ev spineapi.EventPayload) {
	if ev.EventType != spineapi.EventTypeDataChange || ev.Entity == nil {
		return
	}
	b.mu.Lock()
	target := b.ski
	b.mu.Unlock()
	if target == "" || normalizeSKI(ev.Ski) != target {
		return
	}

	source := "?"
	if ev.CmdClassifier != nil {
		source = string(*ev.CmdClassifier)
	}

	switch d := ev.Data.(type) {
	case *model.MeasurementDescriptionListDataType:
		b.onDescriptions(ev.Entity, d)
	case *model.MeasurementListDataType:
		b.onValues(ev.Entity, d, source)
	case *model.DeviceDiagnosisStateDataType:
		b.onDiagnosis(d)
	}
}

func (b *Bridge) onDescriptions(e spineapi.EntityRemoteInterface, d *model.MeasurementDescriptionListDataType) {
	addr := entityAddress(e)
	b.mu.Lock()
	var flush []Measurement
	for _, item := range d.MeasurementDescriptionData {
		if item.MeasurementId == nil {
			continue
		}
		desc := Description{}
		if item.MeasurementType != nil {
			desc.MeasurementType = string(*item.MeasurementType)
		}
		if item.ScopeType != nil {
			desc.Scope = string(*item.ScopeType)
		}
		if item.Unit != nil {
			desc.Unit = string(*item.Unit)
		}
		key := fmt.Sprintf("%s/%d", addr, *item.MeasurementId)
		b.descs[key] = desc
		if pv, ok := b.pending[key]; ok {
			delete(b.pending, key)
			if m := b.updateLocked(e, addr, uint(*item.MeasurementId), pv); m != nil {
				flush = append(flush, *m)
			}
		}
	}
	pub := b.pub
	b.mu.Unlock()

	if b.cfg.Debug {
		log.Printf("descriptions from %s(%s): %d", e.EntityType(), addr, len(d.MeasurementDescriptionData))
	}
	if pub != nil {
		for _, m := range flush {
			pub.Measurement(m)
		}
	}
}

func (b *Bridge) onValues(e spineapi.EntityRemoteInterface, d *model.MeasurementListDataType, source string) {
	addr := entityAddress(e)
	now := time.Now()
	var out []Measurement
	askDescriptions := false

	b.mu.Lock()
	for _, item := range d.MeasurementData {
		if item.MeasurementId == nil || item.Value == nil {
			continue
		}
		pv := pendingValue{value: item.Value.GetValue(), source: source, at: now}
		if item.ValueState != nil {
			pv.valueState = string(*item.ValueState)
		}
		id := uint(*item.MeasurementId)
		key := fmt.Sprintf("%s/%d", addr, id)
		if _, ok := b.descs[key]; !ok {
			b.pending[key] = pv
			if now.Sub(b.descAsked[addr]) > time.Minute {
				b.descAsked[addr] = now
				askDescriptions = true
			}
			continue
		}
		if m := b.updateLocked(e, addr, id, pv); m != nil {
			out = append(out, *m)
		}
	}
	pub := b.pub
	b.mu.Unlock()

	if askDescriptions {
		if m, err := client.NewMeasurement(b.local, e); err == nil {
			_, _ = m.RequestDescriptions(nil, nil)
		}
	}
	for _, m := range out {
		if b.cfg.Debug {
			log.Printf("%-6s %s %s = %s %s", m.Source, m.Entity, m.Name, formatValue(m.Value), m.Unit)
		}
		if pub != nil {
			pub.Measurement(m)
		}
	}
}

// updateLocked stores a value for which the description is known.
func (b *Bridge) updateLocked(e spineapi.EntityRemoteInterface, addr string, id uint, pv pendingValue) *Measurement {
	key := fmt.Sprintf("%s/%d", addr, id)
	m, ok := b.measures[key]
	if !ok {
		m = newMeasurement(string(e.EntityType()), addr, id, b.descs[key])
		b.measures[key] = m
		log.Printf("New sensor: %s (%s, %s)", m.Name, m.Entity, m.Unit)
	}
	m.Value = pv.value
	m.ValueState = pv.valueState
	m.Source = pv.source
	m.Updated = pv.at
	b.lastData = pv.at
	b.reconnectTried = false
	b.statValues++
	if pv.source == "notify" {
		b.statPushed++
	}
	cp := *m
	return &cp
}

// ---- polling and watchdog ----

func (b *Bridge) poll() {
	b.mu.Lock()
	ski := b.ski
	b.lastPoll = time.Now()
	b.mu.Unlock()

	dev := b.svc.LocalDevice().RemoteDeviceForSki(ski)
	if dev == nil {
		return
	}
	for _, e := range dev.Entities() {
		b.requestOperatingState(e)
		if e.FeatureOfTypeAndRole(model.FeatureTypeTypeMeasurement, model.RoleTypeServer) == nil {
			continue
		}
		m, err := client.NewMeasurement(b.local, e)
		if err != nil {
			continue
		}
		if !m.HasSubscription() {
			if _, err := m.Subscribe(); err != nil && b.cfg.Debug {
				log.Printf("subscribe %s: %v", e.EntityType(), err)
			}
			_, _ = m.RequestDescriptions(nil, nil)
		}
		if _, err := m.RequestData(nil, nil); err != nil && b.cfg.Debug {
			log.Printf("request %s: %v", e.EntityType(), err)
		}
	}
	// Safety net for devices that do not push every change.
	if e := b.lpcEntity(); e != nil {
		b.requestLPCData(e)
	}
	if b.hvac != nil {
		if e := b.entityFor(b.hvac.dhwSP); e != nil {
			b.hvac.dhwSP.connect(e) // subscribes if needed, then requests the data
		}
		b.refreshHVAC()
	}
}

func (b *Bridge) loop() {
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	for now := range t.C {
		b.mu.Lock()
		connected := b.connected
		gotData := !b.lastData.IsZero() && b.lastData.After(b.connectedAt)
		sincePoll := now.Sub(b.lastPoll)
		// Time without any value, whatever the connection does. On 14
		// October 2026 the VR940 stopped sending at 01:18 and the connection
		// then flapped every minute for four hours; measuring per connection
		// restarted the clock each time, so the watchdog never acted.
		since := b.lastData
		if since.IsZero() || since.Before(b.started) {
			since = b.started
		}
		noData := now.Sub(since)
		reconnectTried := b.reconnectTried
		pub := b.pub
		var stats string
		if b.statSince.IsZero() {
			b.statSince = now
		} else if now.Sub(b.statSince) >= statsEvery {
			// A quiet log must not look the same as a stuck bridge.
			stats = fmt.Sprintf("Last hour: %d values received (%d pushed by the device), connected: %v",
				b.statValues, b.statPushed, connected)
			b.statValues, b.statPushed, b.statSince = 0, 0, now
		}
		b.mu.Unlock()

		if stats != "" {
			log.Print(stats)
		}
		if pub != nil {
			pub.Refresh(now, b.cfg.staleAfter())
		}

		// Watchdog. A fresh process has always brought the VR940 back; an
		// in-process reconnect has not. So: one reconnect, then exit and
		// let the Supervisor start a clean process.
		switch {
		case noData > b.cfg.staleAfter()+exitAfterReconnect:
			log.Printf("No data for %s despite a reconnect; exiting so the Supervisor restarts the add-on", noData.Round(time.Second))
			os.Exit(1)
		case noData > b.cfg.staleAfter() && !reconnectTried:
			b.mu.Lock()
			b.reconnectTried = true
			b.mu.Unlock()
			log.Printf("No data for %s, reconnecting", noData.Round(time.Second))
			b.svc.DisconnectService(b.identity(), "stale data")
			continue
		}

		if !connected {
			continue
		}
		b.checkLPCExpiry(now)
		b.keepLPC(now)
		b.fixLPCLeftover()

		if sincePoll >= b.cfg.pollInterval() || (!gotData && sincePoll >= initialPollEvery) {
			b.poll()
		}
	}
}

// ---- api.ServiceReaderInterface ----

func (b *Bridge) RemoteServiceConnected(_ api.ServiceInterface, id shipapi.ServiceIdentity) {
	ski := id.SKI
	if normalizeSKI(ski) != b.currentSKI() {
		return
	}
	log.Printf("Connected to %s", ski)
	b.mu.Lock()
	b.connected = true
	b.connectedAt = time.Now()
	b.lastPoll = time.Time{}
	b.lpcChecked = false
	b.lpcLeftoverDone, b.lpcLeftoverTries = false, 0
	pub := b.pub
	b.mu.Unlock()
	if pub != nil {
		pub.SetConnected(true)
	}
}

func (b *Bridge) RemoteServiceDisconnected(_ api.ServiceInterface, id shipapi.ServiceIdentity) {
	ski := id.SKI
	if normalizeSKI(ski) != b.currentSKI() {
		return
	}
	b.mu.Lock()
	was := b.connected
	b.connected = false
	pub := b.pub
	b.mu.Unlock()
	if was {
		log.Printf("Disconnected from %s", ski)
	}
	if pub != nil {
		pub.SetConnected(false)
	}
}

func (b *Bridge) currentSKI() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ski
}

func (b *Bridge) VisibleRemoteMdnsServicesUpdated(_ api.ServiceInterface, entries []shipapi.RemoteMdnsService) {
	b.mu.Lock()
	for _, e := range entries {
		ski := normalizeSKI(e.Ski)
		if _, seen := b.candidates[ski]; !seen {
			log.Printf("Found EEBUS service: %s %s (%s) ski=%s", e.Brand, e.Model, e.Type, ski)
		}
		b.candidates[ski] = e
	}
	target := b.ski
	pub := b.pub
	var info *DeviceInfo
	if c, ok := b.candidates[target]; ok && target != "" {
		b.device.Brand, b.device.Model, b.device.Name = c.Brand, c.Model, c.Name
		d := b.device
		info = &d
	}
	b.mu.Unlock()

	if target != "" {
		if pub != nil && info != nil {
			pub.SetDevice(*info)
		}
		return
	}

	// No device_ski configured: only pick a device when the choice is
	// unambiguous. Energy managers (other bridges, evcc, ...) are skipped.
	var picks []shipapi.RemoteMdnsService
	for _, e := range entries {
		if isEnergyManager(e) {
			continue
		}
		picks = append(picks, e)
	}
	switch len(picks) {
	case 1:
		b.useSKI(normalizeSKI(picks[0].Ski))
	case 0:
	default:
		log.Printf("Found %d EEBUS devices; set device_ski to choose one", len(picks))
	}
}

func (b *Bridge) ServiceUpdated(shipapi.ServiceIdentity) {}

func (b *Bridge) ServiceAutoTrusted(api.ServiceInterface, shipapi.ServiceIdentity) {}

func (b *Bridge) ServiceAutoTrustFailed(api.ServiceInterface, shipapi.ServiceIdentity, error) {}

func (b *Bridge) ServiceAutoTrustRemoved(api.ServiceInterface, shipapi.ServiceIdentity, string) {}

// identity is the SHIP identity of the device we talk to.
func (b *Bridge) identity() shipapi.ServiceIdentity {
	b.mu.Lock()
	defer b.mu.Unlock()
	shipID := ""
	if c, ok := b.candidates[b.ski]; ok {
		shipID = c.ShipID
	}
	return shipapi.NewServiceIdentity(b.ski, "", shipID)
}

func isEnergyManager(s shipapi.RemoteMdnsService) bool {
	if s.Type == string(model.DeviceTypeTypeEnergyManagementSystem) {
		return true
	}
	for _, c := range s.Categories {
		if c == shipapi.DeviceCategoryTypeEnergyManagementSystem {
			return true
		}
	}
	return false
}

func (b *Bridge) ServicePairingDetailUpdate(id shipapi.ServiceIdentity, d *shipapi.ConnectionStateDetail) {
	ski := id.SKI
	if normalizeSKI(ski) != b.currentSKI() {
		return
	}
	switch d.State() {
	case shipapi.ConnectionStateRemoteDeniedTrust:
		log.Printf("%s denied trust: trust this bridge (SKI %s) in the manufacturer app", ski, b.svc.LocalService().SKI())
	case shipapi.ConnectionStateError:
		if d.Error() != nil && strings.Contains(d.Error().Error(), "4452") {
			// The device retries every ~20 s while untrusted; say it once
			// every few minutes instead of flooding the log.
			b.mu.Lock()
			quiet := time.Since(b.lastRejectLog) < 5*time.Minute
			if !quiet {
				b.lastRejectLog = time.Now()
			}
			b.mu.Unlock()
			if !quiet {
				log.Printf("%s rejected the connection. Either this bridge is not trusted yet (SKI %s), or another EEBUS manager is connected; most devices accept only one.", ski, b.svc.LocalService().SKI())
			}
		} else if b.cfg.Debug {
			log.Printf("connection error with %s: %v", ski, d.Error())
		}
	}
}
