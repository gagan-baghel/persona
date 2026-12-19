package nodeiphone

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/modules/phone-extra/iphone"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The session's errors reach the manager with their code, and with whether the operation was sent when the session
// can tell; a bridge's own answer is left to its code.
func TestIPhoneSessionErrors(t *testing.T) {
	for _, c := range []struct {
		err  error
		code string
		sent string
	}{
		{&iphone.Error{Code: iphone.CodeNotPaired, Message: "no record"}, "not_paired", proto.IPhoneNotSent},
		{&iphone.Error{Code: iphone.CodeUnreachable}, "unreachable", proto.IPhoneNotSent},
		{&iphone.Error{Code: iphone.CodeUncertain}, "uncertain", proto.IPhoneMaybeSent},
		{errors.New("plain"), "", proto.IPhoneMaybeSent},
		{&iphone.Error{Code: "locked"}, "locked", ""},
	} {
		var e *rpc.Error
		if !errors.As(iphoneSessionErr(c.err), &e) || e.Code != c.code {
			t.Fatalf("%v: %+v", c.err, e)
		}
		var d proto.IPhoneErrorData
		_ = json.Unmarshal(e.Data, &d)
		if d.Sent != c.sent {
			t.Errorf("%v: sent %q", c.err, d.Sent)
		}
	}
	// A bridge's refusal is not sent by its code, through the call's classification.
	err := iphoneStepErr(context.Background(), context.Background(), "do", iphoneSessionErr(&iphone.Error{Code: "locked"}), iphoneCallDefault, false)
	if code, sent := iphoneCallErr(t, err); code != "locked" || sent != proto.IPhoneNotSent {
		t.Fatalf("locked: %s %s", code, sent)
	}
}

// Through a real iphone.Manager with a stand-in bridge: its version, a phone on USB, and no pairing record.
func TestIPhoneSessionsWithAStandInBridge(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands in for the bridge")
	}
	bridge := filepath.Join(t.TempDir(), "persona-iphone-bridge")
	script := `#!/bin/sh
case "$1" in
version) echo "persona-iphone-bridge 0.1.0 (wire 1)" ;;
usb-list) echo '[{"udid":"00008110-000A1B2C3D4E5F60","name":"Phone","product_version":"18.1","model":"iPhone16,2"}]' ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(bridge, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(iphone.BridgeEnv, bridge)
	m := iphone.New(t.TempDir())
	t.Cleanup(m.Close)
	useIPhones(t, nil, nil)
	iphones = iphoneSessions{func() *iphone.Manager { return m }}
	iphoneBridgeSeen.at = time.Time{}
	t.Cleanup(func() { iphoneBridgeSeen.at = time.Time{} })

	p := Status(context.Background())
	if !p.Installed || p.Version != "0.1.0" || p.Note != iphoneNoteNonePaired || len(p.Devices) != 1 {
		t.Fatalf("status %+v", p)
	}
	if d := p.Devices[0]; d.ID != "00008110-000A1B2C3D4E5F60" || !d.USB || d.Paired || d.ProductType != "iPhone16,2" || d.IOS != "18.1" || d.Note != iphoneNoteUSB {
		t.Fatalf("the phone on USB %+v", d)
	}
	_, err := Call(context.Background(), json.RawMessage(`{"op":"look"}`))
	if code, sent := iphoneCallErr(t, err); code != "not_paired" || sent != proto.IPhoneNotSent {
		t.Fatalf("nothing paired: %s %s", code, sent)
	}
}

func testBridgeRelease(t *testing.T, version, countFile string) ([]byte, iphone.InstallSource) {
	t.Helper()
	body := []byte("#!/bin/sh\n" +
		"if [ \"$1\" = \"version\" ]; then\n" +
		"  printf x >> '" + countFile + "'\n" +
		"  echo 'persona-iphone-bridge " + version + " (wire 1)'\n" +
		"  exit 0\n" +
		"fi\n" +
		"echo '[]'\n")
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	outer := sha256.Sum256(buf.Bytes())
	inner := sha256.Sum256(body)
	return buf.Bytes(), iphone.InstallSource{
		Size:         int64(buf.Len()),
		SHA256:       hex.EncodeToString(outer[:]),
		BinarySHA256: hex.EncodeToString(inner[:]),
	}
}

func waitInstallDone(t *testing.T, m *iphone.Manager) {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(10 * time.Second)
	for {
		j := m.Job()
		if j == nil || j.State != iphone.JobRunning {
			if j == nil || j.State != iphone.JobDone {
				t.Fatalf("install job = %+v, want done", j)
			}
			return
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal("install job timed out")
		}
	}
}

func TestIPhoneBridgeCacheUpdatesAfterInstallUpgradeAndCanceledProbe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands in for the bridge")
	}
	home := t.TempDir()
	countFile := filepath.Join(t.TempDir(), "version-count")
	t.Setenv("PERSONA_HOME", home)
	t.Setenv(iphone.BridgeEnv, "")
	t.Setenv("PATH", t.TempDir())

	gzV1, srcV1 := testBridgeRelease(t, "0.1.0", countFile)
	gzV2, srcV2 := testBridgeRelease(t, "0.2.0", countFile)

	v1Release := make(chan struct{})
	v2Release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.gz":
			<-v1Release
			_, _ = w.Write(gzV1)
		case "/v2.gz":
			<-v2Release
			_, _ = w.Write(gzV2)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	m := iphone.New(filepath.Join(home, "iphone"))
	t.Cleanup(m.Close)
	useIPhones(t, nil, nil)
	iphones = iphoneSessions{func() *iphone.Manager { return m }}
	iphoneBridgeSeen.Lock()
	iphoneBridgeSeen.at = time.Time{}
	iphoneBridgeSeen.Unlock()
	t.Cleanup(func() {
		iphoneBridgeSeen.Lock()
		iphoneBridgeSeen.at = time.Time{}
		iphoneBridgeSeen.Unlock()
	})

	ctx := context.Background()

	// 1. Fresh install: Install() calls Status() while download is still in flight; once done, Status() must immediately see v0.1.0.
	if st := Status(ctx); st.Installed {
		t.Fatalf("before install: got installed=%v, want false", st.Installed)
	}
	srcV1.URLs = []string{srv.URL + "/v1.gz"}
	rawV1, err := json.Marshal(srcV1)
	if err != nil {
		t.Fatal(err)
	}
	inFlight, err := Install(ctx, rawV1)
	if err != nil {
		t.Fatalf("Install v1: %v", err)
	}
	if inFlight.Installed {
		t.Fatalf("during v1 install: got installed=true before release")
	}
	close(v1Release)
	waitInstallDone(t, m)

	st := Status(ctx)
	if !st.Installed || st.Version != "0.1.0" {
		t.Fatalf("after v1 install: got installed=%v version=%q, want true / 0.1.0", st.Installed, st.Version)
	}

	// 2. Steady-state polling reuses the cached version without re-running the bridge binary.
	beforeCount, _ := os.ReadFile(countFile)
	if st2 := Status(ctx); !st2.Installed || st2.Version != "0.1.0" {
		t.Fatalf("steady-state status: got installed=%v version=%q", st2.Installed, st2.Version)
	}
	afterCount, _ := os.ReadFile(countFile)
	if len(afterCount) != len(beforeCount) {
		t.Fatalf("steady-state polling ran bridge version again: %d -> %d", len(beforeCount), len(afterCount))
	}

	// 3. In-place upgrade: Install() calls Status() while v2 download is in flight (seeing v0.1.0); once done, Status() must immediately see v0.2.0.
	srcV2.URLs = []string{srv.URL + "/v2.gz"}
	rawV2, err := json.Marshal(srcV2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Install(ctx, rawV2); err != nil {
		t.Fatalf("Install v2: %v", err)
	}
	close(v2Release)
	waitInstallDone(t, m)

	st = Status(ctx)
	if !st.Installed || st.Version != "0.2.0" {
		t.Fatalf("after v2 upgrade: got installed=%v version=%q, want true / 0.2.0", st.Installed, st.Version)
	}

	// 4. A canceled context probe on a cold cache must not poison the cached version as empty.
	iphoneBridgeSeen.Lock()
	iphoneBridgeSeen.at = time.Time{}
	iphoneBridgeSeen.Unlock()

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_ = Status(canceled)

	st = Status(ctx)
	if !st.Installed || strings.TrimSpace(st.Version) != "0.2.0" {
		t.Fatalf("after canceled probe: got installed=%v version=%q, want true / 0.2.0", st.Installed, st.Version)
	}
}
