package herdr

import (
	"context"
	"encoding/json"
	"testing"
)

func TestReloadConfigRequiresAppliedStatus(t *testing.T) {
	for _, status := range []string{"applied", "partial", "failed", "unknown", ""} {
		t.Run(status, func(t *testing.T) {
			socket := fakeServer(t, func(method string, params map[string]any) string {
				if method != "server.reload_config" || len(params) != 0 {
					t.Errorf("request: %s %v", method, params)
				}
				data, _ := json.Marshal(map[string]any{"type": "config_reload", "status": status, "diagnostics": []string{"test diagnostic"}})
				return `"result":` + string(data)
			})
			client := &Client{Socket: socket, Bin: "missing-herdr"}
			if err := client.ReloadConfig(context.Background()); (err == nil) != (status == "applied") {
				t.Fatalf("status=%q error=%v", status, err)
			}
		})
	}
}

func TestReloadConfigRefusesOtherResponse(t *testing.T) {
	socket := fakeServer(t, func(string, map[string]any) string { return `"result":{"type":"ok","status":"applied"}` })
	if err := (&Client{Socket: socket, Bin: "missing-herdr"}).ReloadConfig(t.Context()); err == nil {
		t.Fatal("unverified response accepted")
	}
}
