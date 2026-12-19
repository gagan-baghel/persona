package cardreport

import "testing"

func TestClassify(t *testing.T) {
	tests := []struct {
		name      string
		raw       string
		wantLocal bool
		wantPath  string
		wantCode  string
	}{
		{name: "https", raw: "https://example.com/r.md"},
		{name: "http", raw: "http://hub:18660/x"},
		{name: "absolute md", raw: "/data00/home/me/.scratch/a.md", wantLocal: true, wantPath: "/data00/home/me/.scratch/a.md"},
		{name: "markdown ext", raw: "/tmp/a.markdown", wantLocal: true, wantPath: "/tmp/a.markdown"},
		{name: "txt ext", raw: "/tmp/a.txt", wantLocal: true, wantPath: "/tmp/a.txt"},
		{name: "file scheme", raw: "file:///data00/home/me/.scratch/a.md", wantLocal: true, wantPath: "/data00/home/me/.scratch/a.md"},
		{name: "file localhost", raw: "file://localhost/tmp/a.md", wantLocal: true, wantPath: "/tmp/a.md"},
		{name: "file encoded", raw: "file:///tmp/my%20report.md", wantLocal: true, wantPath: "/tmp/my report.md"},
		{name: "file remote host", raw: "file://otherhost/tmp/a.md", wantCode: CodePath},
		{name: "traversal", raw: "/tmp/../etc/passwd", wantCode: CodePath},
		{name: "tilde", raw: "~/.scratch/a.md", wantCode: CodePath},
		{name: "backslash", raw: `/tmp\a.md`, wantCode: CodePath},
		{name: "wrong ext", raw: "/tmp/a.png", wantCode: CodeType},
		{name: "relative", raw: "scratch/a.md", wantCode: CodePath},
		{name: "javascript", raw: "javascript:alert(1)", wantCode: CodePath},
		{name: "empty", raw: "  "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			local, p, code := Classify(tc.raw)
			if local != tc.wantLocal {
				t.Fatalf("local=%v path=%q code=%q, want local=%v", local, p, code, tc.wantLocal)
			}
			if tc.wantPath != "" && p != tc.wantPath {
				t.Fatalf("path=%q want %q", p, tc.wantPath)
			}
			if tc.wantCode != "" && code != tc.wantCode {
				t.Fatalf("code=%q want %q", code, tc.wantCode)
			}
			if tc.wantLocal && !IsLocal(tc.raw) {
				t.Fatalf("IsLocal false for %q", tc.raw)
			}
		})
	}
}
