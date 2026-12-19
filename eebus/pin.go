package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// pinnedSKIFile holds the SKI of the device that was picked automatically
// (no device_ski configured). Without it the add-on would trust whichever
// single EEBUS device shows up after every restart, so a second device on
// the network (or a spoofed mDNS announcement) could take its place.
// Trust on first use: the first pick is kept until device_ski is set or
// this file is removed.
const pinnedSKIFile = "pinned_device_ski"

func loadPinnedSKI(dataDir string) string {
	raw, err := os.ReadFile(filepath.Join(dataDir, pinnedSKIFile))
	if err != nil {
		return ""
	}
	ski := normalizeSKI(strings.TrimSpace(string(raw)))
	if !validSKI(ski) {
		return ""
	}
	return ski
}

func savePinnedSKI(dataDir, ski string) error {
	ski = normalizeSKI(ski)
	if !validSKI(ski) {
		return fmt.Errorf("invalid SKI %q", ski)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(dataDir, pinnedSKIFile+".tmp")
	if err := os.WriteFile(tmp, []byte(ski+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dataDir, pinnedSKIFile))
}

// validSKI: an EEBUS SKI is the 160-bit subject key identifier, 40 hex digits.
func validSKI(ski string) bool {
	if len(ski) != 40 {
		return false
	}
	for _, c := range ski {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

// parseFinite parses a number from MQTT. strconv accepts "NaN" and "Inf";
// those must never reach the device (math.Min/Max pass NaN through, so a
// NaN power limit went to the heat pump unchanged).
func parseFinite(s string) (float64, error) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, errors.New("not a finite number")
	}
	return v, nil
}
