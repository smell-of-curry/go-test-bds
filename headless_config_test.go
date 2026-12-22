package main

import (
	"os"
	"strings"
	"testing"
)

func TestReadConfigAllowsDisabledLegacySettings(t *testing.T) {
	t.Chdir(t.TempDir())
	old := os.Args
	t.Cleanup(func() { os.Args = old })
	os.Args = []string{"gotestbds"}
	for _, key := range []string{"ADDRESS", "BOTS", "BOT_NAME", "RECORD", "VIEWER", "SHADOW_LISTEN", "ITEM_INTERACTION_TRANSPORT"} {
		t.Setenv("GOTESTBDS_"+key, "")
	}
	// Newly created files must no longer offer any removed modes.
	if _, err := ReadConfig(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("config.toml")
	if err != nil || strings.Contains(string(data), "Viewer") || strings.Contains(string(data), "Shadow") || strings.Contains(string(data), "Record") {
		t.Fatalf("unexpected default config %q (%v)", data, err)
	}
	const oldConfig = `[Network]
ServerAddress = "http://127.0.0.1:19134"
[Bots]
Name = "Test"
Count = 2
[Viewer]
Enabled = false
Address = "127.0.0.1:24680"
`
	if err := os.WriteFile("config.toml", []byte(oldConfig), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := ReadConfig()
	if err != nil || c.Network.ServerAddress != "http://127.0.0.1:19134" || c.Bots.Name != "Test" || c.Bots.Count != 2 {
		t.Fatalf("legacy headless settings: %+v (%v)", c, err)
	}
	for _, wanted := range []string{`[Viewer]
Enabled = true`, `[Shadow]
Listen = "127.0.0.1:19133"`, `Record = "./take"`} {
		if err := os.WriteFile("config.toml", []byte(wanted), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadConfig(); err == nil || !strings.Contains(err.Error(), "removed") {
			t.Fatalf("active legacy configuration %q: %v", wanted, err)
		}
	}
}

func TestRetiredCaptureEnvironmentCannotStartOrdinaryBots(t *testing.T) {
	for k, v := range map[string]string{"VIEWER": "true", "RECORD": "./take", "SHADOW_LISTEN": "127.0.0.1:19133"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv("GOTESTBDS_"+k, v)
			if err := (fileConfig{}).validateHeadless(); err == nil {
				t.Fatal("expected removed mode to require migration")
			}
		})
	}
}
