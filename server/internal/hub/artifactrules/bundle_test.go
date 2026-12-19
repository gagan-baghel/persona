package artifactrules

import (
	"archive/zip"
	"bytes"
	"testing"
)

func bundleTestLimits() Limits {
	// The zero root ArtifactsLimitsConfig reaches ExtractZip/ValidateFiles through effective(), which supplies
	// the same three bundle limits these tests exercise.
	return NewLimits(50<<20, 10<<20, 1000)
}

func buildBundleTestZip(t *testing.T, entries map[string]string) []byte {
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

func TestValidateFilesPathHygieneAndAbsoluteWarning(t *testing.T) {
	limits := bundleTestLimits()

	// Path traversal, disallowed extension, and credential filename must be rejected.
	for _, bad := range []struct {
		path string
		body []byte
	}{
		{"../etc/passwd", []byte("x")},
		{"script.sh", []byte("#!/bin/sh")},
		{".env", []byte("SECRET=1")},
		{"nested/id_rsa", []byte("key")},
	} {
		files := []File{
			NewFile("index.html", "text/html; charset=utf-8", []byte("<html></html>")),
			NewFile(bad.path, "", bad.body),
		}
		if _, _, err := ValidateFiles(files, limits, modePath); err == nil {
			t.Errorf("expected validation error for bad file %q, got nil", bad.path)
		}
	}

	// Root-relative /assets/ path emits a non-blocking warning in path mode.
	_, warnings, err := ValidateFiles([]File{
		NewFile("index.html", "text/html; charset=utf-8", []byte(`<script src="/assets/index-abc.js"></script>`)),
		NewFile("assets/index-abc.js", "text/javascript; charset=utf-8", []byte(`console.log(1)`)),
	}, limits, modePath)
	if err != nil {
		t.Fatalf("ValidateFiles valid: %v", err)
	}
	foundAbsWarn := false
	for _, w := range warnings {
		if w.Kind == "absolute_asset_path" {
			foundAbsWarn = true
		}
	}
	if !foundAbsWarn {
		t.Fatalf("expected absolute_asset_path warning in path mode, got %+v", warnings)
	}
}

func TestExtractZipDoesNotUnwrapUnsafeTopLevelPrefixes(t *testing.T) {
	limits := bundleTestLimits()

	t.Run("unwraps benign single top-level directory", func(t *testing.T) {
		raw := buildBundleTestZip(t, map[string]string{
			"dist/index.html": "<!doctype html><html><body>ok</body></html>",
			"dist/app.js":     "console.log(1);",
		})
		extracted, err := ExtractZip(raw, limits)
		if err != nil {
			t.Fatalf("ExtractZip: %v", err)
		}
		entries, _, err := ValidateFiles(extracted, limits, modePath)
		if err != nil {
			t.Fatalf("ValidateFiles: %v", err)
		}
		if len(entries) != 2 {
			t.Fatalf("got %d entries, want 2", len(entries))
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
			raw := buildBundleTestZip(t, tc.entries)
			extracted, err := ExtractZip(raw, limits)
			if err != nil {
				return
			}
			if _, _, err := ValidateFiles(extracted, limits, modePath); err == nil {
				t.Fatalf("expected zip with unsafe top-level prefix (%s) to be rejected, but ValidateFiles accepted %+v", tc.name, extracted)
			}
		})
	}
}

func TestExtractZipSkipsDotSlashMacOSXAndDirEntry(t *testing.T) {
	limits := bundleTestLimits()

	t.Run("root archive with dot-slash macosx metadata and root dir entry", func(t *testing.T) {
		raw := buildBundleTestZip(t, map[string]string{
			"./":                      "",
			"./index.html":            "<!doctype html><html><body>ok</body></html>",
			"./__MACOSX/":             "",
			"./__MACOSX/._index.html": "appledouble",
			"./.DS_Store":             "ds",
		})
		extracted, err := ExtractZip(raw, limits)
		if err != nil {
			t.Fatalf("ExtractZip: %v", err)
		}
		entries, _, err := ValidateFiles(extracted, limits, modePath)
		if err != nil {
			t.Fatalf("ValidateFiles: %v", err)
		}
		if len(entries) != 1 || entries[0].Path != "index.html" {
			t.Fatalf("got entries %+v, want only index.html", entries)
		}
	})

	t.Run("single top-level folder unwraps despite dot-slash macosx sibling", func(t *testing.T) {
		raw := buildBundleTestZip(t, map[string]string{
			"./dist/index.html":            "<!doctype html><html><body>ok</body></html>",
			"./dist/app.js":                "console.log(1);",
			"./__MACOSX/dist/._index.html": "appledouble",
		})
		extracted, err := ExtractZip(raw, limits)
		if err != nil {
			t.Fatalf("ExtractZip: %v", err)
		}
		entries, _, err := ValidateFiles(extracted, limits, modePath)
		if err != nil {
			t.Fatalf("ValidateFiles: %v", err)
		}
		if len(entries) != 2 || entries[0].Path != "app.js" || entries[1].Path != "index.html" {
			t.Fatalf("got entries %+v, want unwrapped [app.js, index.html]", entries)
		}
	})
}
