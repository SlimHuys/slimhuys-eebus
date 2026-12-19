package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMQTTTLSOffIsPlain(t *testing.T) {
	c, err := mqttTLSConfig(Config{MQTTHost: "core-mosquitto"})
	if err != nil || c != nil {
		t.Fatalf("got %v, %v", c, err)
	}
}

func TestMQTTTLSVerifiesCertificate(t *testing.T) {
	c, err := mqttTLSConfig(Config{MQTTHost: "broker.lan", MQTTTLS: true})
	if err != nil || c == nil {
		t.Fatalf("got %v, %v", c, err)
	}
	if c.InsecureSkipVerify || c.ServerName != "broker.lan" {
		t.Fatalf("unsafe config: %+v", c)
	}
}

func TestMQTTTLSRejectsBadCAFile(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "ca.pem")
	_ = os.WriteFile(bad, []byte("geen certificaat"), 0o600)
	if _, err := mqttTLSConfig(Config{MQTTHost: "b", MQTTTLS: true, MQTTCAFile: bad}); err == nil {
		t.Fatal("accepted a CA file without certificates")
	}
	if _, err := mqttTLSConfig(Config{MQTTHost: "b", MQTTCAFile: bad}); err == nil {
		t.Fatal("accepted a CA file with TLS off")
	}
}

func TestReadOnlyDropsCommandHandler(t *testing.T) {
	cfg := defaultConfig()
	cfg.MQTTHost = "localhost"
	cfg.ReadOnly = true
	p := NewPublisher(cfg, DeviceInfo{SKI: testSKI}, &Bridge{})
	if p.handler != nil {
		t.Fatal("read_only publisher still has a command handler")
	}
}
