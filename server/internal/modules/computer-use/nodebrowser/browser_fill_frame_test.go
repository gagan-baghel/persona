package nodebrowser

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// fillFrameSite is the origin of the fake page's sign-in frame: another host of the page's site (fillSite).
const fillFrameSite = "https://signin.example.com"

// callWithFrameFills is callWithFills from a manager that sends the items' websites, websites for each of the three.
func callWithFrameFills(t *testing.T, tickets *fakeFillTickets, script string, websites []string) map[string]any {
	t.Helper()
	staged := stageFillForTest(t, tickets, fillTestUser, fillTestPassword, fillTestOTP)
	sec := proto.BrowserSecretFill{Ticket: staged.Ticket, Site: fillSite, Items: fillItems()}
	if websites != nil {
		sec.FrameWebsites = [][]string{websites, websites, websites}
	}
	_, out, err := callBrowser(t, map[string]any{"session": "persona-fill", "script": script, "screenshot": true, "secrets": sec})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// frameField is field id of frame (the element's id) on page p1 now.
func (f *fakeEgo) frameField(frame, id string) map[string]any {
	for _, raw := range f.read()["pages"].(map[string]any)["p1"].(map[string]any)["fields"].([]any) {
		fl := raw.(map[string]any)
		if fl["id"] != frame {
			continue
		}
		for _, inner := range fl["fields"].([]any) {
			if x := inner.(map[string]any); x["id"] == id {
				return x
			}
		}
		f.t.Fatalf("frame %s has no field %s", frame, id)
	}
	f.t.Fatalf("no frame %s", frame)
	return nil
}

// fillFrameMethods are the debugging-protocol methods that reach into a frame. (The node's wrapper of the assistant's
// script routes downloads with Browser. and Page.setDownloadBehavior before the script runs.)
var fillFrameMethods = []string{"Runtime.evaluate", "DOM.describeNode", "Page.createIsolatedWorld", "Runtime.callFunctionOn", "Page.getFrameTree"}

// cdpBy are the processes that sent each frame method to the fake: pid by method.
func (f *fakeEgo) cdpBy() map[string][]float64 {
	raw, _ := os.ReadFile(f.logf)
	out := map[string][]float64{}
	for _, line := range strings.Split(string(raw), "\n") {
		var e struct {
			CDP string  `json:"cdp"`
			PID float64 `json:"pid"`
		}
		if json.Unmarshal([]byte(line), &e) == nil && slices.Contains(fillFrameMethods, e.CDP) {
			out[e.CDP] = append(out[e.CDP], e.PID)
		}
	}
	return out
}

// assistantPID is the process that ran the assistant's script (the fake names each script <time>-<pid>.js).
func (f *fakeEgo) assistantPID() float64 {
	entries, _ := os.ReadDir(f.scripts)
	for _, e := range entries {
		raw, _ := os.ReadFile(filepath.Join(f.scripts, e.Name()))
		if strings.Contains(string(raw), "__personaRun") {
			var pid float64
			_, pidText, _ := strings.Cut(strings.TrimSuffix(e.Name(), ".js"), "-")
			_ = json.Unmarshal([]byte(pidText), &pid)
			return pid
		}
	}
	f.t.Fatal("no assistant script")
	return 0
}

func TestBrowserFillFillsInsideAFrameOnTheItemsWebsites(t *testing.T) {
	ego := newFakeEgo(t, fillSite+"/")
	tickets := installFillTestSeam(t)
	out := callWithFrameFills(t, tickets, `
await page.fill("#fuser", {secret: "op://Personal/Example Login/username"});
await page.fill("#fpw", {secret: "op://Personal/Example Login/password"});
const blocked = [];
for (const f of [() => page.cdp("Page.createIsolatedWorld", {frameId: "frame-signin"}), () => page.cdp("Runtime.callFunctionOn", {}),
  () => task.cdp("Target.getTargets"), () => page.evaluate(() => 1)]) {
  try { await f(); blocked.push("open"); } catch (e) { blocked.push(e.code || e.message); }
}
return { blocked };`, []string{"example.com"})
	raw, _ := json.Marshal(out)
	noValues(t, "the call's result", string(raw))
	if out["secret_fills"] != float64(2) || out["secret_fields_cleared"] != float64(2) || out["secret_clear_error"] != nil {
		t.Fatalf("result %s", raw)
	}
	for i, b := range out["value"].(map[string]any)["blocked"].([]any) {
		if b != "browser_secret_mode" {
			t.Errorf("restricted call %d answered %v: the script reached the debugging protocol", i, b)
		}
	}
	for _, id := range []string{"fuser", "fpw"} {
		fl := ego.frameField("signin", id)
		// Filled (input, change), then emptied by the clearing (input, change); nothing left in it.
		if v, _ := fl["value"].(string); v != "" || len(fl["events"].([]any)) != 4 {
			t.Fatalf("frame field %s after the call: %v", id, fl)
		}
	}
	// The frame was reached only from the node's own processes, never from the one that ran the assistant's code.
	assistant := ego.assistantPID()
	used := ego.cdpBy()
	for _, m := range []string{"DOM.describeNode", "Page.createIsolatedWorld", "Runtime.callFunctionOn"} {
		if len(used[m]) == 0 {
			t.Fatalf("the node did not use %s: %v", m, used)
		}
	}
	for m, pids := range used {
		if slices.Contains(pids, assistant) {
			t.Fatalf("the assistant's process sent %s", m)
		}
	}
	scripts := ego.assistantScripts()
	if len(scripts) != 1 {
		t.Fatalf("%d assistant scripts", len(scripts))
	}
	noValues(t, "the assistant's script", scripts[0])
	for _, raw := range ego.read()["pages"].(map[string]any)["p1"].(map[string]any)["fields"].([]any) {
		if attrs, _ := raw.(map[string]any)["attrs"].(map[string]any); len(attrs) != 0 {
			t.Fatalf("a mark stayed on the page: %v", raw)
		}
	}
}

func TestBrowserFillRefusesAFrameOffTheItemsWebsites(t *testing.T) {
	for _, c := range []struct {
		name, target, code string
		websites           []string
	}{
		// The page alone is on the item: a frame of another host of the same site is not (no "same registrable domain").
		{"a frame of the site not on the item", "#fpw", "frame_site", []string{"login.example.com"}},
		{"a third-party frame on the page", "#wpw", "frame_site", []string{"example.com"}},
		{"a frame of another site", "#rpw", "frame", []string{"example.com", "example.org"}},
		{"a field of the wrong type in an allowed frame", "#fq", "type", []string{"example.com"}},
		{"an older manager", "#fpw", "frame", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			ego := newFakeEgo(t, fillSite+"/")
			tickets := installFillTestSeam(t)
			out := callWithFrameFills(t, tickets, `await page.fill(`+jsString(c.target)+`, {secret: "op://Personal/Example Login/password"});
return 'should not get here';`, c.websites)
			raw, _ := json.Marshal(out)
			noValues(t, "the result", string(raw))
			if msg, _ := out["error"].(string); !strings.Contains(msg+" "+anyString(out["code"]), c.code) {
				t.Fatalf("result %s; want an error with %q", raw, c.code)
			}
			t.Logf("%s: %v (code %v)", c.name, out["error"], out["code"])
			if out["secret_fills"] != float64(0) {
				t.Fatalf("filled: %s", raw)
			}
			for _, f := range [][2]string{{"signin", "fpw"}, {"signin", "fq"}, {"widget", "wpw"}, {"remote", "rpw"}} {
				if fl := ego.frameField(f[0], f[1]); fl["value"] != nil || fl["events"] != nil {
					t.Fatalf("frame field %v was touched: %v", f, fl)
				}
			}
			if used := ego.cdpBy(); c.websites == nil && len(used) != 0 {
				t.Fatalf("an older manager's call used the debugging protocol: %v", used)
			}
		})
	}
}

func TestBrowserFillClearsAFrameBeforeTheNextCallWhenItCouldNot(t *testing.T) {
	ego := newFakeEgo(t, fillSite+"/")
	tickets := installFillTestSeam(t)
	state := ego.read()
	state["failClear"] = true
	ego.write(state)
	out := callWithFrameFills(t, tickets, `await page.fill("#fpw", {secret: "op://Personal/Example Login/password"}); return 1;`, []string{"example.com"})
	if out["secret_clear_error"] == nil || ego.frameField("signin", "fpw")["value"] != fillTestPassword {
		t.Fatalf("result %v: the clearing was meant to fail", out)
	}
	state = ego.read()
	delete(state, "failClear")
	ego.write(state)
	_, out, err := callBrowser(t, map[string]any{"session": "persona-fill", "script": `return 1;`})
	if err != nil || out["secret_clear_error"] != nil || ego.frameField("signin", "fpw")["value"] != "" {
		t.Fatalf("after: %v, %v, the frame's field still holds a value", out, err)
	}
}

func TestBrowserFillNeedsOneListOfFrameWebsitesPerReference(t *testing.T) {
	newFakeEgo(t, fillSite+"/")
	tickets := installFillTestSeam(t)
	staged := stageFillForTest(t, tickets, fillTestUser, fillTestPassword, fillTestOTP)
	_, _, err := callBrowser(t, map[string]any{"session": "persona-fill", "script": "return 1;", "secrets": proto.BrowserSecretFill{
		Ticket: staged.Ticket, Site: fillSite, Items: fillItems(), FrameWebsites: [][]string{{"example.com"}}}})
	if err == nil || !strings.Contains(err.Error(), "one list of frame websites per reference") {
		t.Fatalf("err = %v", err)
	}
}

func TestFrameAllowedOnlyOnEveryItemsWebsites(t *testing.T) {
	f := &browserFill{frameSites: [][]string{{"example.com"}, {"https://signin.example.com", "https://login.example.com"}}}
	for origin, want := range map[string]bool{
		"https://signin.example.com":      true,
		"https://other.example.com":       false, // on the first item only
		"https://signin.example.com/":     false, // an origin exactly, as the browser reports one
		"http://signin.example.com":       false,
		"https://signin.example.com:8443": false,
		"null":                            false, // an opaque origin (a sandboxed frame)
		"":                                false,
	} {
		if got := f.frameAllowed(origin); got != want {
			t.Errorf("frameAllowed(%q) = %v", origin, got)
		}
	}
	if (&browserFill{}).frameAllowed("https://signin.example.com") {
		t.Fatal("a call without the items' websites (an older manager) allowed a frame")
	}
}
