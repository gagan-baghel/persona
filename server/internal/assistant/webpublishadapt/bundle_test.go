package webpublishadapt

import (
	"archive/zip"
	"bytes"
	"testing"
)

func buildTestZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %q: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("zip write %q: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestExtractZipArchiveDoesNotUnwrapUnsafeTopLevelPrefixes(t *testing.T) {
	limits := bundleLimits{
		maxSiteBytes: defaultMaxSiteBytes,
		maxFileBytes: defaultMaxFileBytes,
		maxFiles:     defaultMaxFiles,
	}

	t.Run("unwraps benign single top-level directory", func(t *testing.T) {
		raw := buildTestZip(t, map[string]string{
			"dist/index.html": "<!doctype html><html><body>ok</body></html>",
			"dist/app.js":     "console.log(1);",
		})
		extracted, err := extractZipArchive(raw, limits)
		if err != nil {
			t.Fatalf("extractZipArchive: %v", err)
		}
		files, _, err := prepareBundle(extracted, limits)
		if err != nil {
			t.Fatalf("prepareBundle: %v", err)
		}
		if len(files) != 2 {
			t.Fatalf("got %d files, want 2", len(files))
		}
	})

	rejected := []struct {
		name    string
		entries map[string]string
	}{
		{
			name: "parent_traversal_prefix",
			entries: map[string]string{
				"../index.html": "<html>pwn</html>",
				"../app.js":     "alert(1)",
			},
		},
		{
			name: "nested_dot_prefix",
			entries: map[string]string{
				"././index.html": "<html>dot</html>",
				"././app.js":     "console.log(1)",
			},
		},
		{
			name: "aws_credential_dir_prefix",
			entries: map[string]string{
				".aws/index.html":  "<html>ok</html>",
				".aws/config.json": `{"profile":"prod"}`,
			},
		},
		{
			name: "git_credential_dir_prefix",
			entries: map[string]string{
				".git/index.html": "<html>ok</html>",
				".git/HEAD.txt":   "ref: refs/heads/main",
			},
		},
		{
			name: "ssh_credential_dir_prefix",
			entries: map[string]string{
				".ssh/index.html": "<html>ok</html>",
				".ssh/config.txt": "Host prod",
			},
		},
		{
			name: "env_credential_dir_prefix",
			entries: map[string]string{
				".env.prod/index.html": "<html>ok</html>",
				".env.prod/vars.json":  `{"token":"secret"}`,
			},
		},
		{
			name: "reserved_persona_prefix",
			entries: map[string]string{
				"__persona/index.html": "<html>reserved</html>",
			},
		},
		{
			name: "reserved_state_prefix",
			entries: map[string]string{
				"__state/index.html": "<html>reserved</html>",
			},
		},
	}

	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			raw := buildTestZip(t, tc.entries)
			extracted, err := extractZipArchive(raw, limits)
			if err != nil {
				return
			}
			if _, _, err := prepareBundle(extracted, limits); err == nil {
				t.Fatalf("expected zip with unsafe top-level prefix (%s) to be rejected, but prepareBundle accepted %+v", tc.name, extracted)
			}
		})
	}
}
