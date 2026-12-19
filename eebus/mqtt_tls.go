package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
)

// mqttTLSConfig returns nil for a plain connection. With mqtt_tls the broker
// certificate is always verified (never InsecureSkipVerify): the MQTT
// password travels over this connection.
func mqttTLSConfig(cfg Config) (*tls.Config, error) {
	if !cfg.MQTTTLS {
		if cfg.MQTTCAFile != "" {
			return nil, errors.New("mqtt_ca_file is set but mqtt_tls is off")
		}
		return nil, nil
	}
	c := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: cfg.MQTTHost}
	if cfg.MQTTCAFile != "" {
		pem, err := os.ReadFile(cfg.MQTTCAFile)
		if err != nil {
			return nil, fmt.Errorf("read mqtt_ca_file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("mqtt_ca_file %s contains no PEM certificate", cfg.MQTTCAFile)
		}
		c.RootCAs = pool
	}
	return c, nil
}
