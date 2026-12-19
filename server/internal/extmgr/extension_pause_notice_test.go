package extmgr

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

// A pause of an extension's auto-restart is recorded once in its audit log and pushed once, actively, to every
// device in its language, under the extension's own collapse id.
func TestExtensionPausedRecordsAndPushes(t *testing.T) {
	for _, tc := range []struct {
		name, reason, body, signal string
		oom                        bool
		count                      int
	}{
		{name: "suspected OOM", oom: true, count: 3, signal: "SIGKILL", reason: "suspected_oom", body: "hub-extension_paused.suspected_oom_body"},
		{name: "crashes", count: 6, reason: "crashes", body: "hub-extension_paused.crashes_body"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, store := extensionTestHub(t)
			names := map[i18n.Lang]string{i18n.En: "Demo", i18n.ZhHans: "演示", i18n.Ja: "デモ"}
			h.extensionPaused("demo", func(l i18n.Lang) string { return names[l] }, tc.oom, tc.count, tc.signal, nil)

			audits := store.audits()
			if len(audits) != 1 || audits[0].plugin != "demo" || audits[0].action != auditExtensionRestartPaused || audits[0].actor != "host" {
				t.Fatalf("audits %+v, want one auto_restart_paused for demo", audits)
			}
			var detail struct {
				Reason string `json:"reason"`
				Count  int    `json:"count"`
				Window string `json:"window"`
				Signal string `json:"signal"`
			}
			if err := json.Unmarshal(audits[0].detail, &detail); err != nil || detail.Reason != tc.reason || detail.Count != tc.count ||
				detail.Window == "" || detail.Signal != tc.signal {
				t.Fatalf("audit detail %s (%v)", audits[0].detail, err)
			}

			th := hubOf(h)
			th.mu.Lock()
			pushes := append([]map[string]any(nil), th.pushes...)
			th.mu.Unlock()
			if len(pushes) != 1 || pushes[0]["collapse_id"] != "extension_paused.demo" || pushes[0]["level"] != "P0" {
				t.Fatalf("pushes %v, want one P0 push under extension_paused.demo", pushes)
			}
			raw, _ := json.Marshal(pushes[0]["payloads"])
			var payloads map[string]struct {
				APS struct {
					Alert struct {
						Title string `json:"title"`
						Body  string `json:"body"`
					} `json:"alert"`
					Level string `json:"interruption-level"`
				} `json:"aps"`
				Paused struct {
					Extension string `json:"extension"`
					Reason    string `json:"reason"`
				} `json:"extension_paused"`
			}
			if err := json.Unmarshal(raw, &payloads); err != nil || len(payloads) != len(i18n.Langs) {
				t.Fatalf("payloads %s (%v), want one per language", raw, err)
			}
			for _, l := range i18n.Langs {
				p := payloads[string(l)]
				a := i18n.Args{"name": names[l]}
				if p.APS.Alert.Title != i18n.T(l, "hub-extension_paused.title", a) || p.APS.Alert.Body != i18n.T(l, tc.body, a) ||
					p.APS.Level != "active" || p.Paused.Extension != "demo" || p.Paused.Reason != tc.reason {
					t.Fatalf("%s payload %+v", l, p)
				}
			}
		})
	}
}

// A runtime that was replaced while its pause was being recorded pushes nothing: the audit stays, the stale alert goes.
func TestExtensionPausedSkipsAReplacedRuntime(t *testing.T) {
	h, store := extensionTestHub(t)
	h.extensionPaused("demo", nil, false, 6, "", func() bool { return false })
	if len(store.audits()) != 1 {
		t.Fatalf("audits %+v, want the pause recorded", store.audits())
	}
	th := hubOf(h)
	th.mu.Lock()
	defer th.mu.Unlock()
	if len(th.pushes) != 0 {
		t.Fatalf("a replaced runtime pushed %v", th.pushes)
	}
}
