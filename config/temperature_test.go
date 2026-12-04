package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultTemperatureIsOmitted(t *testing.T) {
	withConfigDir(t)
	if err := LoadE(); err != nil {
		t.Fatalf("LoadE: %v", err)
	}
	if config.Temperature != TemperatureOmitted || config.TemperatureSent() {
		t.Fatalf("default temperature = %v, want the omitted sentinel", config.Temperature)
	}
	// The sentinel survives a save/reload round-trip (current schema, no
	// migration involved).
	if err := SaveE(); err != nil {
		t.Fatalf("SaveE: %v", err)
	}
	if err := LoadE(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if config.Temperature != TemperatureOmitted {
		t.Fatalf("temperature after reload = %v, want the omitted sentinel", config.Temperature)
	}
}

func TestLoadMigratesTemperatureDefaultToOmitted(t *testing.T) {
	cases := []struct {
		name   string
		stored string
		want   float64
	}{
		{"old default", `"temperature":0.1,`, TemperatureOmitted},
		{"missing key", ``, TemperatureOmitted},
		{"explicit zero", `"temperature":0,`, 0},
		{"explicit choice", `"temperature":0.8,`, 0.8},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := withConfigDir(t)
			doc := `{"schema":17,` + tc.stored + `"provider":"gemini","model":"gemini-2.0-flash"}`
			if err := os.WriteFile(filepath.Join(dir, configFileName), []byte(doc), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := LoadE(); err != nil {
				t.Fatalf("LoadE: %v", err)
			}
			if config.Temperature != tc.want {
				t.Fatalf("temperature = %v, want %v", config.Temperature, tc.want)
			}
			if config.Schema != CurrentSchemaVersion {
				t.Fatalf("schema = %d, want %d", config.Schema, CurrentSchemaVersion)
			}
		})
	}
}
