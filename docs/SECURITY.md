# Beveiliging — SlimHuys EEBUS-add-on

Laatste ronde: 19-12-2026 (versie 0.4.0).

## Wat er staat

- **Vertrouwen van het apparaat (trust on first use).** Zonder `device_ski`
  kiest de add-on het enige EEBUS-apparaat op het netwerk en onthoudt dat in
  `/data/pinned_device_ski` (0600). Daarna worden andere apparaten genegeerd.
  Wisselen: `device_ski` instellen of het bestand weghalen.
  Code: `eebus/pin.go`.
- **Invoer via MQTT.** Getallen gaan door `parseFinite`: `NaN`/`Inf` worden
  geweigerd (ze glipten door `math.Min/Max`). `SetLPCLimit` controleert het
  nog een keer. Code: `eebus/pin.go`, `eebus/lpc.go`.
- **Alleen lezen.** `read_only: true` zet de opdracht-handler uit: geen
  abonnement op de `…/set`-topics. Wie op de broker kan publiceren kan anders
  de warmtepomp sturen.
- **MQTT via TLS.** `mqtt_tls` (ssl://, TLS 1.2+, certificaat altijd
  gecontroleerd, nooit `InsecureSkipVerify`), optioneel `mqtt_ca_file` uit
  `/ssl` (alleen-lezen gemount). Code: `eebus/mqtt_tls.go`.
- **Images** op digest gepind in de `Dockerfile`; CI-actions op commit-SHA.

## Bewust zo gelaten / open punten

- **Container draait als root.** `/data` (EEBUS-certificaat, gekozen
  apparaat) is van root in een HA-add-on. Een wissel naar een andere
  gebruiker kan het bestaande certificaat onleesbaar maken; dan moet de
  gebruiker de add-on opnieuw vertrouwen in de fabrikant-app. Alleen doen met
  een migratiestap (chown bij de start) en een test op een echte VR940.
- **eebus-go is een fork** (`github.com/volschin/eebus-go`,
  pseudo-versie `v0.7.1-0.20260731151816-4b2730e630aa` via `replace` in
  `go.mod`, dus vast op één commit; `go.sum` controleert de inhoud). Reden:
  fixes voor de VR940 die upstream (enbility) nog niet heeft. Terug naar
  upstream zodra die release er is; bij elke bijwerking de diff van de fork
  lezen.
- **Standaard geen TLS en geen alleen-lezen.** Bestaande installaties
  gedragen zich zoals voorheen; de Mosquitto-add-on van HA draait lokaal met
  gebruikersnaam/wachtwoord.
