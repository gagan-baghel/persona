package visualevidence

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPreflightRefusesOnlyUnrecoverableDeterministicShots(t *testing.T) {
	shots := []struct{ label, key, path, preview, code string }{
		{"Missing", "", "/work/missing.png", "", CodeNotFound},
		{"Wrong type", "", "/work/fake.png", "https://preview.example.com/fake", CodeInvalidFormat},
		{"Node offline", "", "/work/remote.png", "", CodeRemoteUnavailable},
		{"Already uploaded", "img_v3_ready_key", "/work/old.png", "", CodeInvalidPath},
	}
	var read []int
	refused, warnings := Preflight(context.Background(), len(shots),
		func(i int) (string, string, string, string) {
			s := shots[i]
			return s.label, s.key, s.path, s.preview
		},
		func(_ context.Context, i int) (string, error) {
			read = append(read, i)
			if shots[i].code == "" {
				return "", nil
			}
			return shots[i].code, errors.New("read failed: /private/raw/path.png")
		}, time.Second, 2*time.Second)
	if len(refused) != 1 || !strings.Contains(refused[0], "screenshots[0]") ||
		!strings.Contains(refused[0], `"Missing"`) || !strings.Contains(refused[0], CodeNotFound) {
		t.Fatalf("refused = %#v, want the missing first screenshot only", refused)
	}
	if strings.Contains(strings.Join(refused, "\n"), "/private/raw") {
		t.Fatalf("refusal leaked the raw OS error: %v", refused)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "screenshots[1]") ||
		!strings.Contains(warnings[0], "preview_url remains available") {
		t.Fatalf("warnings = %#v, want preview-backed wrong-type warning", warnings)
	}
	if len(read) != 3 || read[0] != 0 || read[1] != 1 || read[2] != 2 {
		t.Fatalf("read indexes = %v, want 0,1,2 (valid img_key skipped)", read)
	}
}

func TestPreflightSizeAndFormatAreRefusedWithFix(t *testing.T) {
	for _, code := range []string{CodeInvalidPath, CodeInvalidFormat, CodeTooLarge, CodeLocalUnreadable, CodeTodoImage} {
		t.Run(code, func(t *testing.T) {
			refused, _ := Preflight(context.Background(), 1,
				func(int) (string, string, string, string) { return "Shot", "", "/work/a.png", "" },
				func(context.Context, int) (string, error) { return code, errors.New("bad") },
				time.Second, time.Second)
			if len(refused) != 1 || !strings.Contains(refused[0], "Fix:") {
				t.Fatalf("refused = %v, want actionable fix", refused)
			}
		})
	}
}

func TestTransientCodesStayFailOpen(t *testing.T) {
	for _, code := range []string{"timeout", "upload_failed", CodeRemoteUnavailable} {
		if Deterministic(code) {
			t.Errorf("%s classified deterministic", code)
		}
	}
	if !Deterministic("read_failed") || !Deterministic(CodeNotFound) {
		t.Error("legacy read_failed and split not_found must be refusal codes")
	}
}

func TestPreflightTimeoutDoesNotRefuse(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	refused, _ := Preflight(ctx, 1,
		func(int) (string, string, string, string) { return "Slow", "", "/work/a.png", "" },
		func(context.Context, int) (string, error) { return CodeNotFound, errors.New("missing") },
		time.Millisecond, time.Millisecond)
	if len(refused) != 0 {
		t.Fatalf("exhausted budget must fail open, got %v", refused)
	}
}
