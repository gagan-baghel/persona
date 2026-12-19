package health

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const testOfflineKey = "barbell_bench_press"

func catalogTestArchive(t *testing.T, version, invalidPath string) ([]byte, [2][]byte) {
	t.Helper()
	return catalogTestArchiveForEntry(t, version, invalidPath, offlineExerciseIDs[testOfflineKey])
}

func catalogTestArchiveForEntry(t *testing.T, version, invalidPath, id string) ([]byte, [2][]byte) {
	t.Helper()
	var data bytes.Buffer
	gz := gzip.NewWriter(&data)
	tarball := tar.NewWriter(gz)
	add := func(name string, body []byte) {
		t.Helper()
		err := tarball.WriteHeader(&tar.Header{Name: "free-exercise-db-" + version + "/" + name, Mode: 0600, Size: int64(len(body))})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tarball.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	refs := []string{id + "/0.jpg", id + "/1.jpg"}
	index, err := json.Marshal([]catalogExercise{{
		ID: id, Equipment: "barbell", Primary: []string{"chest"}, Secondary: []string{"triceps"},
		Instructions: []string{"Hold the bar above your chest.", "Lower the bar with control."}, Images: refs,
	}})
	if err != nil {
		t.Fatal(err)
	}
	add("LICENSE.md", []byte("This is free and unencumbered software released into the public domain."))
	add("dist/exercises.json", index)
	var frames [2][]byte
	for i, ref := range refs {
		img := image.NewRGBA(image.Rect(0, 0, 32, 24))
		for y := range 24 {
			for x := range 32 {
				img.SetRGBA(x, y, color.RGBA{R: uint8(32 + 32*i), G: uint8(x * 4), B: uint8(y * 8), A: 255})
			}
		}
		var frame bytes.Buffer
		if err := jpeg.Encode(&frame, img, nil); err != nil {
			t.Fatal(err)
		}
		frames[i] = frame.Bytes()
		add("exercises/"+ref, frames[i])
	}
	if invalidPath != "" {
		add(invalidPath, []byte("fixture"))
	}
	if err := tarball.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes(), frames
}

func TestOfflineCatalogUsesReviewedMappingsForInstalledPack(t *testing.T) {
	version := freeExerciseDB.version
	dir := t.TempDir()
	installed := filepath.Join(dir, version)
	if err := os.Mkdir(installed, 0700); err != nil {
		t.Fatal(err)
	}
	const key, id = "cable_single_arm_lateral_raise", "Standing_Low-Pulley_Deltoid_Raise"
	archive, _ := catalogTestArchiveForEntry(t, version, "", id)
	release := catalogTestRelease(version, "", archive)
	if _, err := unpackCatalog(t.Context(), bytes.NewReader(archive), installed, release); err != nil {
		t.Fatal(err)
	}
	// Simulate a pack installed before the added mappings, with deliberately limited fixture assets.
	oldMatches := []byte(`{"barbell_bench_press":"Barbell_Bench_Press_-_Medium_Grip"}`)
	matchesPath := filepath.Join(installed, "matches.json")
	if err := os.WriteFile(matchesPath, oldMatches, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "active.json"), []byte(`"`+version+`"`), 0600); err != nil {
		t.Fatal(err)
	}
	c := newOfflineCatalog(dir)
	pack, phase, _ := c.state()
	if phase != catalogInstalled || pack == nil {
		t.Fatalf("installed catalog phase: %s", phase)
	}
	for key, want := range map[string]string{
		"machine_seated_leg_curl":           "Seated_Leg_Curl",
		"machine_hip_adduction":             "Thigh_Adductor",
		"cable_single_arm_lateral_raise":    "Standing_Low-Pulley_Deltoid_Raise",
		"dumbbell_lateral_raise":            "Side_Lateral_Raise",
		"machine_chest_fly":                 "Butterfly",
		"cable_close_grip_lat_pulldown":     "Close-Grip_Front_Lat_Pulldown",
		"cable_underhand_lat_pulldown":      "Underhand_Cable_Pulldowns",
		"cable_v_bar_lat_pulldown":          "V-Bar_Pulldown",
		"barbell_close_grip_bench_press":    "Close-Grip_Barbell_Bench_Press",
		"dumbbell_neutral_grip_bench_press": "Dumbbell_Bench_Press_with_Neutral_Grip",
		"machine_horizontal_leg_press":      "",
	} {
		if got := pack.matches[key]; got != want {
			t.Errorf("%s: got %q, want %q", key, got, want)
		}
	}
	view := wire.View{Sections: make([]wire.Section, 2)}
	c.addDetail(&view, strengthPageState{}, i18n.En, 15, pack, key)
	var refs []string
	for _, item := range view.Sections[1].Items {
		if item.Src != nil {
			refs = append(refs, item.Src.Ref)
		}
	}
	if len(refs) != 2 || refs[0] != id+"/1.jpg" || refs[1] != id+"/0.jpg" {
		t.Fatalf("start and finish frames: %v", refs)
	}
	for _, key := range []string{"machine_horizontal_leg_press", "machine_seated_leg_curl"} {
		view := wire.View{Sections: make([]wire.Section, 2)}
		c.addDetail(&view, strengthPageState{}, i18n.En, 15, pack, key)
		if len(view.Sections) != 2 || view.Model != nil {
			t.Fatalf("%s displayed a demo without a matched asset", key)
		}
	}
	if raw, err := os.ReadFile(matchesPath); err != nil || !bytes.Equal(raw, oldMatches) {
		t.Fatalf("opening an installed package rewrote its matches: %s, %v", raw, err)
	}
}

func catalogTestRelease(version, url string, archive []byte) catalogRelease {
	digest := sha256.Sum256(archive)
	return catalogRelease{version: version, url: url, sha256: hex.EncodeToString(digest[:]), downloadBytes: int64(len(archive)), unpackedLimit: 128 << 10, entryLimit: 20}
}

func awaitCatalog(t *testing.T, events <-chan struct{}, c *offlineCatalog, want string) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		if _, got, _ := c.state(); got == want {
			return
		}
		select {
		case <-events:
		case <-deadline.C:
			_, got, _ := c.state()
			t.Fatalf("phase = %s, want %s", got, want)
		}
	}
}

func TestOfflineCatalogInstallCancelUpdateAndRestart(t *testing.T) {
	version1, version2 := strings.Repeat("a", 40), strings.Repeat("b", 40)
	first, frames := catalogTestArchive(t, version1, "")
	second, _ := catalogTestArchive(t, version2, "")
	invalid, _ := catalogTestArchive(t, version2, "../outside")
	requested := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected data in archive request")
		}
		switch r.URL.Path {
		case "/first":
			_, _ = w.Write(first)
		case "/second":
			_, _ = w.Write(second)
		case "/invalid":
			_, _ = w.Write(invalid)
		case "/waiting":
			requested <- struct{}{}
			<-r.Context().Done()
		default:
			t.Errorf("unexpected request path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	dir := filepath.Join(t.TempDir(), "catalog")
	c := newOfflineCatalog(dir)
	events := make(chan struct{}, 32)
	enabled := func(context.Context) bool { return true }
	changed := func() { events <- struct{}{} }

	c.release = catalogTestRelease(version1, server.URL+"/first", first)
	c.start(t.Context(), enabled, changed)
	awaitCatalog(t, events, c, catalogInstalled)
	pack, _, _ := c.state()
	ref := offlineExerciseIDs[testOfflineKey] + "/0.jpg"
	if pack == nil || pack.version != version1 {
		t.Fatal("first package did not become active")
	}
	if data, _, err := c.image(pack, ref); err != nil || !bytes.Equal(data, frames[0]) {
		t.Fatalf("could not read first frame: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, version1, "UNLICENSE")); err != nil {
		t.Fatal("license missing", err)
	}

	c.release = catalogTestRelease(version2, server.URL+"/waiting", second)
	awaitCatalog(t, events, c, catalogUpdate)
	c.start(t.Context(), enabled, changed)
	select {
	case <-requested:
	case <-time.After(5 * time.Second):
		t.Fatal("update never requested the archive")
	}
	awaitCatalog(t, events, c, catalogDownloading)
	c.cancelTransfer()
	awaitCatalog(t, events, c, catalogUpdate)

	c.release = catalogTestRelease(version2, server.URL+"/second", second)
	c.release.sha256 = strings.Repeat("0", 64)
	c.start(t.Context(), enabled, changed)
	awaitCatalog(t, events, c, catalogFailed)
	if after, _, _ := c.state(); after != pack {
		t.Fatal("checksum failure changed the active package")
	}

	c.release = catalogTestRelease(version2, server.URL+"/invalid", invalid)
	c.start(t.Context(), enabled, changed)
	awaitCatalog(t, events, c, catalogFailed)
	if after, _, _ := c.state(); after != pack {
		t.Fatal("unsafe archive changed the active package")
	}
	if _, err := os.Stat(filepath.Join(dir, version2)); !os.IsNotExist(err) {
		t.Fatalf("unsafe package published: %v", err)
	}

	c.release = catalogTestRelease(version2, server.URL+"/second", second)
	oldToken := c.signMedia(pack, ref, time.Now())
	c.start(t.Context(), enabled, changed)
	awaitCatalog(t, events, c, catalogInstalled)
	if replay, _ := c.openMedia(oldToken, time.Now()); replay != nil {
		t.Fatal("token from replaced version was accepted")
	}
	server.Close()

	restarted := newOfflineCatalog(dir)
	restarted.release = c.release
	after, phase, _ := restarted.state()
	if phase != catalogInstalled || after.version != version2 {
		t.Fatal("successful update did not persist")
	}
	for i, ref := range after.entries[offlineExerciseIDs[testOfflineKey]].Images {
		if data, _, err := restarted.image(after, ref); err != nil || !bytes.Equal(data, frames[i]) {
			t.Fatalf("offline frame %d: %v", i, err)
		}
	}
	if !restarted.uninstall() {
		t.Fatal("uninstall failed")
	}
	awaitCatalog(t, events, restarted, catalogMissing)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("uninstall left the public catalog: %v", err)
	}
}

// The free space New's reading reports where the library unpacks decides before any download: too little fails the
// install as low disk and fetches nothing.
func TestOfflineCatalogRefusesADiskWithoutRoom(t *testing.T) {
	version := strings.Repeat("c", 40)
	archive, _ := catalogTestArchive(t, version, "")
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write(archive)
	}))
	defer server.Close()
	c := newOfflineCatalog(filepath.Join(t.TempDir(), "catalog"))
	c.release = catalogTestRelease(version, server.URL+"/pack", archive)
	var asked atomic.Value
	c.freeBytes = func(dir string) (int64, bool) {
		asked.Store(dir)
		return c.release.downloadBytes + c.release.unpackedLimit - 1, true
	}
	events := make(chan struct{}, 8)
	c.start(t.Context(), func(context.Context) bool { return true }, func() { events <- struct{}{} })
	awaitCatalog(t, events, c, catalogFailed)
	dir, _ := asked.Load().(string)
	if _, _, lowDisk := c.state(); !lowDisk || requests.Load() != 0 || !strings.HasPrefix(dir, c.dir) {
		t.Fatalf("low disk %v after %d requests, space read for %q: want the low-disk failure before any download", lowDisk, requests.Load(), dir)
	}
}

type offlinePageHost struct {
	Host
	ctx     context.Context
	on      atomic.Bool
	changed chan struct{}
}

func (h *offlinePageHost) UIVersion() int                            { return 15 }
func (h *offlinePageHost) RunCtx() context.Context                   { return h.ctx }
func (h *offlinePageHost) StrengthAtlasEnabled(context.Context) bool { return h.on.Load() }

func (h *offlinePageHost) Event(_ context.Context, event map[string]any) {
	if len(event) == 1 && event["type"] == "health_strength" {
		h.changed <- struct{}{}
	}
}

func catalogPage(t *testing.T, s *Service, state, action, lang string, version int, bridge bool) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(wire.UIRequest{State: state, Action: action, Context: &wire.UIContext{Locale: lang, UIVersion: version}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/api/v1/assistant/health/intake/ui?space=health", bytes.NewReader(body))
	r.Header.Set(RoleHeader, "full")
	if bridge {
		r.Header.Set(assistantwire.HealthCatalogHeader, "1")
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestOfflineCatalogPageAndMedia(t *testing.T) {
	ctx := i18n.With(t.Context(), i18n.En)
	st := &memStrengthArchiveStore{}
	if err := st.PutSetting(ctx, healthItemsKey, healthItemsSetting{Items: []string{"strength"}, Revision: 1}); err != nil {
		t.Fatal(err)
	}
	s := newServiceOn(t, newFakeHub(), st)
	host := &offlinePageHost{Host: s.h, ctx: ctx, changed: make(chan struct{}, 32)}
	s.h = host
	dir := filepath.Join(t.TempDir(), "health-assets", "catalog")
	s.catalog = newOfflineCatalog(dir)
	version := strings.Repeat("a", 40)
	archive, frames := catalogTestArchive(t, version, "")
	var requests atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.RequestURI() != "/version" {
			t.Errorf("unexpected upstream target %s", r.URL.RequestURI())
		}
		_, _ = w.Write(archive)
	}))
	defer mock.Close()
	s.catalog.release = catalogTestRelease(version, mock.URL+"/version", archive)
	e := createStrengthExercise(t, s, ctx, "stack")
	e.Setting = "Seat 4"
	e.CatalogKey = testOfflineKey
	if _, _, err := st.HealthStrengthExerciseSave(ctx, e); err != nil {
		t.Fatal(err)
	}
	if _, err := st.HealthStrengthSetAdd(ctx, []assistantwire.StrengthSet{
		{ID: healthIntakeUUID("catalog-history"), ExerciseID: e.ID, At: time.Now().Add(-time.Minute), Weight: 40, Reps: 8},
	}); err != nil {
		t.Fatal(err)
	}
	draftResult, err := strengthCall(s, ctx, `{"action":"draft","sets":[{"exercise":"`+e.ID+`","weight":40,"reps":8}]}`)
	if err != nil {
		t.Fatal(err)
	}
	var draft struct{ Draft, Card string }
	if err := json.Unmarshal([]byte(draftResult), &draft); err != nil {
		t.Fatal(err)
	}
	exercise := `{"page":"strength.exercise","exercise":"` + e.ID + `"}`
	overview := `{"page":"strength.overview"}`
	home := `{"page":"strength.home"}`
	edit := `{"page":"strength.edit","draft":"` + draft.Draft + `"}`
	views := []string{home, overview, exercise, edit}
	langs := []string{"en", "zh-Hans", "ja"}
	before := make(map[[2]string]string)
	for _, state := range views {
		for _, lang := range langs {
			response := catalogPage(t, s, state, "", lang, 15, true)
			if response.Code != 200 || strings.Contains(response.Body.String(), "offline_") {
				t.Fatalf("default leaked catalog: %d %s", response.Code, response.Body)
			}
			before[[2]string{state, lang}] = response.Body.String()
		}
	}
	if w := catalogPage(t, s, overview, "offline_install", "en", 15, true); w.Code != 400 || requests.Load() != 0 {
		t.Fatal("disabled lab could start a download")
	}
	host.on.Store(true)
	dashboardOverview := catalogPage(t, s, `{"page":"strength.overview","home_layout":"dashboard"}`, "", "en", 15, true)
	if dashboardOverview.Code != 200 || !strings.Contains(dashboardOverview.Body.String(), `"key":"offline_library"`) {
		t.Fatal("the dashboard's exercise library could not find the offline controls", dashboardOverview.Body.String())
	}
	if w := catalogPage(t, s, overview, "offline_install", "en", 15, false); w.Code != 400 {
		t.Fatal("older hub or another manager could start a download")
	}
	for _, state := range views {
		w := catalogPage(t, s, state, "", "en", 15, true)
		if w.Code != 200 || strings.Contains(w.Body.String(), `"type":"image"`) || requests.Load() != 0 {
			t.Fatal("viewing a page contacted the upstream")
		}
	}
	installed := catalogPage(t, s, overview, "offline_install", "en", 15, true)
	if installed.Code != 200 {
		t.Fatalf("install: %s", installed.Body)
	}
	awaitCatalog(t, host.changed, s.catalog, catalogInstalled)
	mock.Close()
	if requests.Load() != 1 {
		t.Fatalf("archive requests = %d, want 1", requests.Load())
	}
	s.catalog.release.version = strings.Repeat("b", 40)
	if w := catalogPage(t, s, overview, "offline_install", "en", 15, true); w.Code != 200 {
		t.Fatalf("request update: %s", w.Body)
	}
	awaitCatalog(t, host.changed, s.catalog, catalogFailed)
	// The previous package and exercise detail must still work after the failed update.
	read := func(path, role string, bridge bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path+"?w=320", nil)
		r.Header.Set(RoleHeader, role)
		if bridge {
			r.Header.Set(assistantwire.HealthCatalogHeader, "1")
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	for _, uiVersion := range []int{5, 13, 14, 15} {
		w := catalogPage(t, s, exercise, "", "en", uiVersion, true)
		if w.Code != 200 {
			t.Fatalf("v%d: %s", uiVersion, w.Body)
		}
		var res wire.ActionResult
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.View == nil {
			t.Fatalf("could not decode the page: %v", err)
		}
		// The module draws the muscle map for every version; the core fits it to text below UI 14 and fits the library's
		// sections for older apps (internal/modules/all, TestHealthOfflineLibraryFitsOlderApps).
		if !strings.Contains(w.Body.String(), "40 kg × 8") || !strings.Contains(w.Body.String(), "undo:") ||
			!strings.Contains(w.Body.String(), "Seat 4") || !strings.Contains(w.Body.String(), `"type":"diagram"`) {
			t.Fatalf("history or muscle map missing at v%d", uiVersion)
		}
		if uiVersion < 15 {
			if bytes.Contains(w.Body.Bytes(), []byte(assistantwire.HealthCatalogMediaPrefix)) || bytes.Contains(w.Body.Bytes(), []byte("Hold the bar")) {
				t.Fatalf("v%d got images or open steps", uiVersion)
			}
			opened := catalogPage(t, s, exercise, "offline_steps_show", "en", uiVersion, true)
			if opened.Code != 200 || !strings.Contains(opened.Body.String(), "Hold the bar") {
				t.Fatalf("v%d step action failed", uiVersion)
			}
			continue
		}
		if res.View.Sections[0].Items[1].Text != "Seat 4" || res.View.Sections[1].Title != "Exercise demonstration" ||
			string(res.View.Model.AdditionalProperties["offline_steps"]) != "false" {
			t.Fatal("personal settings order or collapsed steps are wrong")
		}
		var paths []string
		for _, item := range res.View.Sections[1].Items {
			if item.Src != nil {
				if item.Src.URL != "" || item.Src.Ref != "" || item.NoZoom || item.Visible == nil {
					t.Fatal("frame is not a zoomable local image")
				}
				paths = append(paths, item.Src.Path)
			}
		}
		if len(paths) != 2 {
			t.Fatalf("frames = %d, want 2", len(paths))
		}
		for i, path := range paths {
			response := read(path, "full", true)
			if response.Code != 200 || !bytes.Equal(response.Body.Bytes(), frames[i]) || response.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("media entry %d was not served privately: %d", i, response.Code)
			}
		}
		if read(paths[0], "readonly", true).Code != 403 || read(paths[0], "full", false).Code != 403 {
			t.Fatal("a low permission caller or a nondefault manager could read a frame")
		}
		token := strings.TrimPrefix(paths[0], assistantwire.HealthCatalogMediaPrefix)
		replacement := byte('A')
		if token[0] == replacement {
			replacement = 'B'
		}
		badToken := assistantwire.HealthCatalogMediaPrefix + string(replacement) + token[1:]
		if read(badToken, "full", true).Code != 404 {
			t.Fatal("tampered token was accepted")
		}
		pack, _, _ := s.catalog.state()
		ref := pack.entries[offlineExerciseIDs[testOfflineKey]].Images[0]
		expired := s.catalog.signMedia(pack, ref, time.Now().Add(-catalogMediaTTL))
		if read(assistantwire.HealthCatalogMediaPrefix+expired, "full", true).Code != 404 {
			t.Fatal("expired token was accepted")
		}
		if err := os.WriteFile(filepath.Join(dir, version, "images", filepath.FromSlash(ref)), []byte("damaged"), 0600); err != nil {
			t.Fatal(err)
		}
		damaged := catalogPage(t, s, exercise, "", "en", 15, true)
		if read(paths[0], "full", true).Code != 404 || damaged.Code != 200 ||
			bytes.Contains(damaged.Body.Bytes(), []byte(assistantwire.HealthCatalogMediaPrefix)) || !strings.Contains(damaged.Body.String(), "40 kg × 8") {
			t.Fatal("damaged frames did not fall back to the existing details")
		}
		host.on.Store(false)
		if read(paths[1], "full", true).Code != 404 {
			t.Fatal("disabled lab served a previously issued token")
		}
	}
	for _, state := range views {
		for _, lang := range langs {
			if after := catalogPage(t, s, state, "", lang, 15, true); after.Code != 200 || after.Body.String() != before[[2]string{state, lang}] {
				t.Fatalf("disabled view changed: %s/%s", state, lang)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(dir, version, "UNLICENSE")); err != nil {
		t.Fatal("turning off Labs removed the package")
	}
	host.on.Store(true)
	if w := catalogPage(t, s, overview, "offline_remove", "en", 15, true); w.Code != 200 {
		t.Fatalf("uninstall: %s", w.Body)
	}
	exercises, err := st.HealthStrengthExercises(ctx, false)
	sets, setsErr := st.HealthStrengthSets(ctx, assistantwire.StrengthSetFilter{Exercise: e.ID})
	saved, draftErr := st.HealthStrengthDraft(ctx, draft.Draft)
	if err != nil || len(exercises) != 1 || exercises[0].CatalogKey != testOfflineKey || exercises[0].Setting != "Seat 4" ||
		setsErr != nil || len(sets) != 1 || draftErr != nil || saved == nil || saved.Revision != 1 || saved.CardID != draft.Card || saved.CardVersion != 1 {
		t.Fatal("removing public data changed personal records")
	}
}
