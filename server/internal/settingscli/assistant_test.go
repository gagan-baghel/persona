package settingscli

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func fixture(t *testing.T, handle http.HandlerFunc) func(...string) (string, error) {
	t.Helper()
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/assistant" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("wrong route or authorization")
		}
		handle(w, r)
	}))
	t.Cleanup(h.Close)
	home := t.TempDir()
	t.Setenv("PERSONA_HOME", home)
	t.Setenv("PERSONA_LISTEN", "")
	if err := os.WriteFile(filepath.Join(home, "hub.json"), []byte(`{"listen":"`+h.Listener.Addr().String()+`","token":"fixture"}`), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, "credential")
	if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	return func(args ...string) (string, error) {
		t.Helper()
		var out strings.Builder
		if args[0] == "remote" {
			args = append(args[1:], "--hub", h.URL, "--token-file", file)
		}
		err := Settings(t.Context(), args, &out)
		if strings.Contains(out.String(), "fixture") || err != nil && strings.Contains(err.Error(), "fixture") {
			t.Fatal("leaked credential")
		}
		return out.String(), err
	}
}

func TestConversationPinProjectionsAreReadOnly(t *testing.T) {
	for _, key := range []string{"conversation_pins_supported", "conversation_pins_orthogonal", "pinned_conversations", "pinned_directions_migrated"} {
		if access(key, true) != "read-only" || labGroup(key) != "" {
			t.Errorf("%s is not a writable preference", key)
		}
	}
}

func TestProtectedSettings(t *testing.T) {
	run := fixture(t, func(http.ResponseWriter, *http.Request) { t.Error("protected write contacted hub") })
	for _, key := range strings.Fields(`internal_fleet_autonomy orchestration_policy confirm_autonomous auto_approve_reversible_settings
 standing_authorizations permission_defaults default_permission_mode readonly_mode leader_acceptance_prompt auto_review_focus_prompt
 refresh_token my_SECRET db_password service_api_key credential_file device_pairing`) {
		for _, args := range [][]string{{"set", key, "true"}, {"enable", "labs." + key}, {"disable", "assistant." + key}, {"unset", key}} {
			for _, apply := range []bool{false, true} {
				if apply {
					args = append(args, "--apply")
				}
				if _, err := run(args...); !errors.Is(err, ErrProtected) {
					t.Errorf("%v: %v", args, err)
				}
			}
		}
	}
}

func TestSharedLabsParity(t *testing.T) {
	profile := struct {
		assistantwire.UILabs
		Rewind bool `json:"workspace_checkpoint_rewind"`
	}{}
	run := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Error("preview wrote to the hub")
		}
		json.NewEncoder(w).Encode(profile)
	})
	ids := settings.UILabIDs()
	for _, args := range [][]string{{"labs", "--json"}, {"ls", "--labs", "--bool-only", "--json"}} {
		out, err := run(args...)
		if err != nil {
			t.Fatal(err)
		}
		var rows []struct{ Key, Group, Access string }
		if err := json.Unmarshal([]byte(out), &rows); err != nil {
			t.Fatal(err)
		}
		groups := map[string]string{}
		for _, row := range rows {
			if row.Access != "editable" {
				t.Errorf("%s: %s", row.Key, row.Access)
			}
			groups[row.Key] = row.Group
		}
		if len(groups) != len(ids)+1 || groups["workspace_checkpoint_rewind"] != "Assistant" {
			t.Fatalf("%v: %s", args, out)
		}
		for _, id := range ids {
			if groups[id] != "UI" {
				t.Errorf("%v: missing UI Lab %s", args, id)
			}
		}
	}
	for _, id := range ids {
		for _, tc := range []struct {
			op   string
			want any
		}{{"enable", true}, {"disable", false}, {"unset", nil}} {
			got, err := run(tc.op, id, "--json")
			if err != nil || !strings.Contains(got, `"expected_ui_labs":{"`+id+`":null}`) || !strings.Contains(got, `"after":`+encoded(tc.want)) {
				t.Errorf("%s %s: %s (%v)", tc.op, id, got, err)
			}
		}
	}
}

func TestSettingsInspectionAndPreview(t *testing.T) {
	run := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("unexpected write")
		}
		io.WriteString(w, `{"focused_directions":null,"task_detail_tabs":null,"work_guide":true,"visual_answers_density":"auto","notes":"hello","minutes_days":7,"readonly_mode":"off","api_key":"fixture","nested":{"secret":"fixture"}}`)
	})
	for _, tc := range []struct{ args, want string }{
		{"remote ls work --labs --bool-only --json", `"key":"work_guide"`},
		{"labs", "unset (default)"}, {"labs --json", `"group":"UI"`},
		{"get assistant.readonly_mode", "protected"}, {"get labs.work_guide --json", `"value":true`},
		{"get api_key", "[redacted]"}, {"get nested --json", "[redacted]"},
		{"set minutes_days 15", "7 -> 15"},
		{"set notes --json -- --apply", `"after":"--apply"`}, {"set notes hello --json", `"applied":false`},
		{"enable task_detail_tabs --json", `"expected_ui_labs":{"task_detail_tabs":null}`},
		{"enable focused_directions --json", `"expected_ui_labs":{"focused_directions":null}`},
		{"disable assistant.work_guide --json", `"expected_work_guide":true`},
		{"unset focused_directions --json", `"after":null`},
		{"set labs.visual_answers_density compact", `"expected_visual_answers_density":"auto"`},
	} {
		got, err := run(strings.Fields(tc.args)...)
		if err != nil || !strings.Contains(got, tc.want) || strings.Contains(tc.args, "--json") && !json.Valid([]byte(got)) {
			t.Errorf("%s: %q %v", tc.args, got, err)
		}
	}
	for _, args := range []string{"enable missing", "enable labs.code_projects", "enable main_context_menu", "disable notes", "set minutes_days bad", "unset work_guide", "set work_guide maybe", "set visual_answers_density wrong", "set nested true", "ls"} {
		if _, err := run(append(strings.Fields(args), "--apply")...); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
}

func TestSettingsApply(t *testing.T) {
	for _, tc := range []struct{ args, initial, patch, saved, wantError string }{
		{"enable labs.workspace_checkpoint_rewind", `"workspace_checkpoint_rewind":false`, `{"expected_workspace_checkpoint_rewind":false,"workspace_checkpoint_rewind":true}`, `{"workspace_checkpoint_rewind":true}`, ""},
		{"enable labs.work_guide", `"work_guide":false`, `{"expected_work_guide":false,"work_guide":true}`, `{"work_guide":true}`, ""},
		{"enable labs.rpg_role_icons", `"rpg_role_icons":null`, `{"expected_ui_labs":{"rpg_role_icons":null},"rpg_role_icons":true}`, `{"rpg_role_icons":true}`, ""},
		{"enable labs.focused_directions", `"focused_directions":null`, `{"expected_ui_labs":{"focused_directions":null},"focused_directions":true}`, `{"focused_directions":true}`, ""},
		{"unset focused_directions", `"focused_directions":true`, `{"expected_ui_labs":{"focused_directions":true},"focused_directions":null}`, `{"focused_directions":null}`, ""},
		{"unset focused_directions", `"focused_directions":true`, `{"expected_ui_labs":{"focused_directions":true},"focused_directions":null}`, `{}`, "mismatch"},
		{"disable work_guide", `"work_guide":true`, `{"expected_work_guide":true,"work_guide":false}`, `{"work_guide":true}`, "mismatch"},
		{"set work_guide true", `"work_guide":false`, `{"expected_work_guide":false,"work_guide":true}`, "", "409"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			var methods []string
			run := fixture(t, func(w http.ResponseWriter, r *http.Request) {
				methods = append(methods, r.Method)
				if len(methods) == 1 {
					io.WriteString(w, `{"manager":"other",`+tc.initial+"}")
					return
				}
				if r.Header.Get("X-Persona-Manager") != "other" {
					t.Error("manager changed")
				}
				if r.Method == "PUT" {
					b, _ := io.ReadAll(r.Body)
					if string(b) != tc.patch {
						t.Errorf("patch = %s", b)
					}
					if tc.saved == "" {
						http.Error(w, "fixture", 409)
						return
					}
					io.WriteString(w, `{}`)
					return
				}
				io.WriteString(w, tc.saved)
			})
			out, err := run(append(strings.Fields(tc.args), "--apply", "--json")...)
			want := "GET PUT GET"
			if tc.saved == "" {
				want = "GET PUT"
			}
			if strings.Join(methods, " ") != want {
				t.Errorf("methods = %v", methods)
			}
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Errorf("error = %v", err)
				}
			} else if err != nil || !strings.Contains(out, `"applied":true`) {
				t.Errorf("%q %v", out, err)
			}
		})
	}
}

func TestAutoCompactTokensSettings(t *testing.T) {
	compactKeys := map[string]float64{
		"idle_auto_compact_tokens":     300000,
		"main_auto_compact_tokens":     0,
		"agy_idle_auto_compact_tokens": 200000,
	}
	tokenSecrets := []string{"refresh_token", "access_token", "bot_token", "custom_token_limit", "idle_auto_compact_tokens_secret"}
	otherSecrets := []string{"my_SECRET", "db_password", "service_api_key", "credential_file", "device_pairing", "pair_code", "device_pair"}

	for key := range compactKeys {
		if got, want := sensitive(key), settings.SensitiveKey("assistant."+key); got || got != want {
			t.Fatalf("%s: sensitive=%v, settings.SensitiveKey=%v", key, got, want)
		}
		if sensitive("assistant."+key) || protected(key) {
			t.Fatalf("%s must not be sensitive or protected", key)
		}
	}
	for _, key := range tokenSecrets {
		if got, want := sensitive(key), settings.SensitiveKey("assistant."+key); !got || got != want {
			t.Fatalf("%s: sensitive=%v, settings.SensitiveKey=%v", key, got, want)
		}
	}
	for _, key := range otherSecrets {
		if !sensitive(key) || !protected(key) || visible(key, "fixture") != "[redacted]" {
			t.Fatalf("%s must remain sensitive, protected, and redacted", key)
		}
	}

	state := map[string]any{
		"manager":                      "other",
		"idle_auto_compact_tokens":     float64(300000),
		"main_auto_compact_tokens":     float64(0),
		"agy_idle_auto_compact_tokens": float64(200000),
		"refresh_token":                "fixture",
		"access_token":                 "fixture",
		"my_secret":                    "fixture",
		"db_password":                  "fixture",
		"service_api_key":              "fixture",
		"credential_file":              "fixture",
		"device_pairing":               "fixture",
	}

	var methods []string
	run := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		if r.Method == http.MethodPut {
			var patch map[string]any
			if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
				t.Fatal(err)
			}
			for k, v := range patch {
				state[k] = v
			}
			io.WriteString(w, `{}`)
			return
		}
		json.NewEncoder(w).Encode(state)
	})

	lsOut, err := run("ls", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Key    string `json:"key"`
		Value  any    `json:"value"`
		Access string `json:"access"`
	}
	if err := json.Unmarshal([]byte(lsOut), &rows); err != nil {
		t.Fatal(err)
	}
	byKey := map[string]struct {
		Value  any
		Access string
	}{}
	for _, row := range rows {
		byKey[row.Key] = struct {
			Value  any
			Access string
		}{row.Value, row.Access}
	}
	for key, want := range compactKeys {
		row, ok := byKey[key]
		if !ok {
			t.Fatalf("ls --json missing %s", key)
		}
		if row.Value != want || row.Access != "editable" {
			t.Fatalf("ls --json %s = %#v (%s), want %v (editable)", key, row.Value, row.Access, want)
		}
		for _, getKey := range []string{key, "assistant." + key} {
			got, err := run("get", getKey, "--json")
			if err != nil {
				t.Fatalf("get %s: %v", getKey, err)
			}
			var single struct {
				Key    string `json:"key"`
				Value  any    `json:"value"`
				Access string `json:"access"`
			}
			if err := json.Unmarshal([]byte(got), &single); err != nil {
				t.Fatal(err)
			}
			if single.Key != key || single.Value != want || single.Access != "editable" {
				t.Fatalf("get %s = %+v, want key=%s value=%v access=editable", getKey, single, key, want)
			}
		}
	}
	for _, secretKey := range []string{"refresh_token", "access_token", "my_secret", "db_password", "service_api_key", "credential_file", "device_pairing"} {
		row, ok := byKey[secretKey]
		if !ok {
			t.Fatalf("ls --json missing %s", secretKey)
		}
		if row.Value != "[redacted]" || row.Access != "protected (read-only)" {
			t.Fatalf("ls --json %s = %#v (%s), want [redacted] (protected (read-only))", secretKey, row.Value, row.Access)
		}
		got, err := run("get", secretKey, "--json")
		if err != nil {
			t.Fatalf("get %s: %v", secretKey, err)
		}
		if !strings.Contains(got, `"value":"[redacted]"`) || !strings.Contains(got, `"access":"protected (read-only)"`) {
			t.Fatalf("get %s = %s", secretKey, got)
		}
	}

	updates := []struct {
		key   string
		value string
		want  float64
	}{
		{"idle_auto_compact_tokens", "120000", 120000},
		{"main_auto_compact_tokens", "250000", 250000},
		{"agy_idle_auto_compact_tokens", "180000", 180000},
		{"main_auto_compact_tokens", "0", 0},
	}
	for _, tc := range updates {
		methods = nil
		preview, err := run("set", tc.key, tc.value, "--json")
		if err != nil {
			t.Fatalf("preview set %s %s: %v", tc.key, tc.value, err)
		}
		if strings.Join(methods, " ") != "GET" || !strings.Contains(preview, `"applied":false`) || !strings.Contains(preview, `"after":`+tc.value) {
			t.Fatalf("preview set %s %s: methods=%v out=%s", tc.key, tc.value, methods, preview)
		}

		methods = nil
		applied, err := run("set", tc.key, tc.value, "--apply", "--json")
		if err != nil {
			t.Fatalf("apply set %s %s: %v", tc.key, tc.value, err)
		}
		if strings.Join(methods, " ") != "GET PUT GET" || !strings.Contains(applied, `"applied":true`) || state[tc.key] != tc.want {
			t.Fatalf("apply set %s %s: methods=%v state=%v out=%s", tc.key, tc.value, methods, state[tc.key], applied)
		}

		for _, badArgs := range [][]string{
			{"set", tc.key, "bad", "--apply"},
			{"set", tc.key, "12.5", "--apply"},
			{"enable", tc.key, "--apply"},
			{"disable", tc.key, "--apply"},
			{"unset", tc.key, "--apply"},
		} {
			methods = nil
			if _, err := run(badArgs...); err == nil {
				t.Fatalf("accepted invalid command %v", badArgs)
			}
			if strings.Contains(strings.Join(methods, " "), "PUT") {
				t.Fatalf("invalid command %v issued PUT", badArgs)
			}
		}
	}
}
