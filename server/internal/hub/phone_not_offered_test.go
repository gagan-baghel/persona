package hub

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// Regression: a connected app that does not offer the Health tools (Apple Health off there), while an older
// registration of the same phone, under its push id from before a reinstall, still lists them. A call must not wait
// for a wake and answer "not connected"; the connected app is not called offline.
func TestAConnectedPhoneWithoutTheToolIsNotCalledOffline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, sink := primaryPhoneHub(t, "phone_device_info")
		iphone := connectPhone(t, h, "iphone", "Test iPhone", "ios", "phone_device_info")
		// The same iPhone's registration from before the reinstall, with Health, as one loaded from an older hub's
		// rows (a registration written now would replace it).
		h.mu.Lock()
		h.phoneTools["iphone-before-reinstall"] = db.PhoneToolRegistration{DeviceID: "iphone-before-reinstall", Platform: "ios",
			CredentialID: "dev_iphone", Tools: phoneToolsNamed("phone_device_info", "phone_health_summary"),
			UpdatedAt: time.Now().Add(-14 * 24 * time.Hour)}
		h.mu.Unlock()

		start := time.Now()
		got := h.callPhone(t.Context(), "phone_health_summary", nil)
		if waited := time.Since(start); waited != 0 {
			t.Fatalf("waited %v for a wake of a phone that is already connected", waited)
		}
		text := textOf(got)
		if !got.IsError || strings.Contains(text, "not connected") || !strings.Contains(text, "is connected") ||
			!strings.Contains(text, "Test iPhone") || !strings.Contains(text, "phone_health_summary") {
			t.Fatalf("result = %+v, want the connected iPhone named and its source said off", got)
		}
		synctest.Wait()
		if n := sink.count("iphone", "background", "") + sink.count("ipad", "background", ""); n != 0 {
			t.Fatalf("pushes = %d, want no wake for a connected phone", n)
		}
		noCallTo(t, iphone)

		// Its other tools still go to it.
		done := callPhoneAsync(h, "phone_device_info", `{}`)
		answerPhoneCall(t, h, iphone, "phone_device_info", `{"model":"iPhone"}`)
		if r := <-done; r.IsError {
			t.Fatalf("phone_device_info = %+v", r)
		}
	})
}

// With no phone connected the answer stays "not connected", after the wake.
func TestNoConnectedPhoneStillSaysNotConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, sink := primaryPhoneHub(t, "phone_health_summary")
		got := h.callPhone(t.Context(), "phone_health_summary", nil)
		if !got.IsError || textOf(got) != phoneNotConnected {
			t.Fatalf("result = %+v, want %q", got, phoneNotConnected)
		}
		synctest.Wait()
		if n := sink.count("iphone", "background", "") + sink.count("ipad", "background", ""); n != 1 {
			t.Fatalf("pushes = %d, want one wake", n)
		}
	})
}

// Another device that is away and offers the tool is still woken while a phone without it is connected.
func TestAnAwayDeviceWithTheToolIsWokenBesideAConnectedOneWithout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, sink := primaryPhoneHub(t, "phone_health_summary")
		connectPhone(t, h, "iphone", "Test iPhone", "ios", "phone_device_info") // Health off on the iPhone
		done := callPhoneAsync(h, "phone_health_summary", `{}`)
		synctest.Wait()
		if got := sink.count("ipad", "background", ""); got != 1 {
			t.Fatalf("pushes to the iPad = %d, want 1 wake", got)
		}
		if got := sink.count("iphone", "background", ""); got != 0 {
			t.Fatalf("the connected iPhone was pushed %d times", got)
		}
		ipad := connectPhone(t, h, "ipad", "Test iPad", "ios", "phone_health_summary")
		answerPhoneCall(t, h, ipad, "phone_health_summary", `{"days":[]}`)
		if r := <-done; r.IsError {
			t.Fatalf("result = %+v, want the iPad's answer", r)
		}
	})
}

// A newer registration under the same credential replaces the older push id's, so its tools are neither listed to
// the model nor woken for; other credentials' registrations stay.
func TestANewPushIDReplacesTheSameCredentialsRegistration(t *testing.T) {
	h, _, _ := primaryPhoneHub(t, "phone_device_info", "phone_health_summary")
	h.setPhoneTools(db.PhoneToolRegistration{DeviceID: "iphone-after-reinstall", Platform: "ios", CredentialID: "dev_iphone",
		Tools: phoneToolsNamed("phone_device_info")})
	waitHelloWrites(t, h)
	h.mu.Lock()
	_, old := h.phoneTools["iphone"]
	_, now := h.phoneTools["iphone-after-reinstall"]
	_, ipad := h.phoneTools["ipad"]
	h.mu.Unlock()
	if old || !now || !ipad {
		t.Fatalf("registrations: old %v, new %v, iPad %v; want only the old one gone", old, now, ipad)
	}
	listed := map[string]bool{}
	for _, tool := range h.phoneToolList() {
		listed[tool.Name] = true
	}
	if !listed["phone_health_summary"] || !listed["phone_device_info"] { // the iPad still offers both
		t.Fatalf("listed = %v", listed)
	}
}

func TestDropReplacedPhoneToolsKeepsCredentiallessRegistrations(t *testing.T) {
	registrations := map[string]db.PhoneToolRegistration{
		"legacy": {DeviceID: "legacy"},
		"old":    {DeviceID: "old", CredentialID: "dev_a"},
		"other":  {DeviceID: "other", CredentialID: "dev_b"},
		"new":    {DeviceID: "new", CredentialID: "dev_a"},
	}
	dropReplacedPhoneToolsLocked(registrations, registrations["new"])
	if _, ok := registrations["old"]; ok || len(registrations) != 3 {
		t.Fatalf("registrations = %v", registrations)
	}
	dropReplacedPhoneToolsLocked(registrations, db.PhoneToolRegistration{DeviceID: "x"}) // no credential: nothing goes
	if len(registrations) != 3 {
		t.Fatalf("a registration without a credential dropped others: %v", registrations)
	}
}
