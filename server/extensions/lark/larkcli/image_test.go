package larkcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPrivateImageLifetime(t *testing.T) {
	failed := errors.New("download failed")
	for _, outcome := range []string{"success", "oversize", "missing", "empty", "directory", "failure", "canceled"} {
		t.Run(outcome, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var dir string
			data, err := DownloadImage(ctx, "om_example", "img_example", 3, func(path string) error {
				dir = filepath.Dir(path)
				info, err := os.Stat(dir)
				if err != nil {
					t.Fatal(err)
				}
				if runtime.GOOS != "windows" && info.Mode().Perm() != 0700 {
					t.Fatalf("temporary permissions %v", info.Mode())
				}
				content := "abc"
				switch outcome {
				case "oversize":
					content += "d"
				case "empty":
					content = ""
				case "missing":
					return nil
				case "directory":
					return os.Mkdir(path, 0700)
				}
				if err := os.WriteFile(path, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
				if outcome == "failure" {
					return failed
				}
				if outcome == "canceled" {
					cancel()
				}
				return nil
			})
			if dir == "" {
				t.Fatal("download never ran")
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("temporary directory remains: %v", err)
			}
			if outcome == "success" {
				if err != nil || string(data) != "abc" {
					t.Fatalf("download = %q, %v", data, err)
				}
			} else if err == nil || data != nil {
				t.Fatalf("unexpected result: %q, %v", data, err)
			}
			if outcome == "failure" && !errors.Is(err, failed) || outcome == "canceled" && !errors.Is(err, context.Canceled) {
				t.Fatalf("lost cause %v", err)
			}
		})
	}
}

func TestRejectInvalidImageBeforeDownload(t *testing.T) {
	for _, pair := range [][2]string{{"om_../x", "img_x"}, {"om_x", "img_/tmp/x"}, {"--other", "img_x"}, {"om_x", "img_"}} {
		if _, err := DownloadImage(t.Context(), pair[0], pair[1], 3, func(string) error { t.Fatal("invalid identifiers reached host"); return nil }); err == nil {
			t.Fatal("invalid resource accepted")
		}
	}
}
