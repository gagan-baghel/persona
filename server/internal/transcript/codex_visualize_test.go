package transcript

import (
	"strings"
	"testing"
)

func vizMarker(raw string) string {
	return string(vizStart) + vizTag + string(vizSep) + raw + string(vizEnd)
}

func TestSplitVisualizations(t *testing.T) {
	t.Run("no marker passes through", func(t *testing.T) {
		in := "just prose, no markers"
		clean, refs := splitVisualizations(in)
		if clean != in || refs != nil {
			t.Fatalf("got %q %v", clean, refs)
		}
	})

	t.Run("single wide marker with title", func(t *testing.T) {
		marker := vizMarker(`{"path":"/home/u/.codex/visualizations/2026/10/28/sess/a.html","mode":"wide","title":"Chart"}`)
		in := "Before prose.\n\n" + marker + "\n\nAfter prose."
		clean, refs := splitVisualizations(in)
		if clean != "Before prose.\n\nAfter prose." {
			t.Fatalf("clean = %q", clean)
		}
		if len(refs) != 1 {
			t.Fatalf("refs = %v", refs)
		}
		r := refs[0]
		want := VisualizationRef{
			Path:  "/home/u/.codex/visualizations/2026/10/28/sess/a.html",
			Mode:  VisualizationModeWide,
			Title: "Chart",
		}
		if r != want {
			t.Fatalf("ref = %+v, want %+v", r, want)
		}
	})

	t.Run("default mode is empty", func(t *testing.T) {
		marker := vizMarker(`{"path":"/tmp/a.html"}`)
		clean, refs := splitVisualizations(marker)
		if clean != "" || len(refs) != 1 || refs[0].Mode != "" || refs[0].Path != "/tmp/a.html" {
			t.Fatalf("got %q %+v", clean, refs)
		}
	})

	t.Run("multiple markers stay in order", func(t *testing.T) {
		m1 := vizMarker(`{"path":"/tmp/a.html"}`)
		m2 := vizMarker(`{"path":"/tmp/b.html"}`)
		in := m1 + "\ntext between\n" + m2
		clean, refs := splitVisualizations(in)
		if clean != "text between" {
			t.Fatalf("clean = %q", clean)
		}
		if len(refs) != 2 || refs[0].Path != "/tmp/a.html" || refs[1].Path != "/tmp/b.html" {
			t.Fatalf("refs = %+v", refs)
		}
	})

	t.Run("marker only message yields no prose", func(t *testing.T) {
		in := vizMarker(`{"path":"/tmp/a.html"}`)
		clean, refs := splitVisualizations(in)
		if clean != "" || len(refs) != 1 {
			t.Fatalf("got %q %v", clean, refs)
		}
	})

	t.Run("windows drive and UNC paths are accepted cross-platform", func(t *testing.T) {
		for _, wantPath := range []string{
			`C:\Users\alice\.codex\visualizations\2026\11\01\sess\chart.html`,
			`D:/codex/visualizations/2026/11/01/sess/chart.html`,
			`\\fileserver\share\codex\visualizations\2026\11\01\sess\chart.html`,
		} {
			escaped := strings.ReplaceAll(wantPath, `\`, `\\`)
			in := vizMarker(`{"path":"` + escaped + `","mode":"wide"}`)
			clean, refs := splitVisualizations(in)
			if clean != "" || len(refs) != 1 || refs[0].Path != wantPath || refs[0].Mode != VisualizationModeWide {
				t.Fatalf("path %q: got clean=%q refs=%+v", wantPath, clean, refs)
			}
		}
	})
}

func TestSplitVisualizationsMalformedKeptVerbatim(t *testing.T) {
	cases := map[string]string{
		"bad json":            vizMarker(`{not json}`),
		"relative path":       vizMarker(`{"path":"relative/a.html"}`),
		"drive-relative path": vizMarker(`{"path":"C:relative\\a.html"}`),
		"backslash-relative":  vizMarker(`{"path":"\\only\\rooted.html"}`),
		"incomplete UNC":      vizMarker(`{"path":"\\\\server"}`),
		"unknown mode":        vizMarker(`{"path":"/tmp/a.html","mode":"narrow"}`),
		"oversize title":      vizMarker(`{"path":"/tmp/a.html","title":"` + strings.Repeat("x", 257) + `"}`),
		"unclosed":            string(vizStart) + vizTag + string(vizSep) + `{"path":"/tmp/a.html"}`,
		"stray rune":          string(vizStart) + "something else",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			clean, refs := splitVisualizations("prose\n" + in)
			if refs != nil {
				t.Fatalf("refs = %v", refs)
			}
			if want := "prose\n" + in; clean != want {
				t.Fatalf("clean = %q, want %q", clean, want)
			}
		})
	}
}

func TestSplitPersonaVisualDirectives(t *testing.T) {
	in := strings.Join([]string{
		"Here is the chart:",
		"",
		`::persona-visual{file="/tmp/sess/visualizations/perf.html" title="Latency \"p95\"" mode="wide"}`,
		"",
		"```markdown",
		`::persona-visual{file="/tmp/sess/visualizations/in-code-fence.html" title="Example"}`,
		"```",
		"",
		`::persona-visual{file="/tmp/sess/visualizations/graph.svg"}`,
		"",
		"Done.",
	}, "\n")

	clean, refs := SplitVisualizations(in)
	if len(refs) != 2 {
		t.Fatalf("len(refs) = %d, want 2: %+v", len(refs), refs)
	}
	if refs[0] != (VisualizationRef{Path: "/tmp/sess/visualizations/perf.html", Title: `Latency "p95"`, Mode: VisualizationModeWide}) {
		t.Fatalf("refs[0] = %+v", refs[0])
	}
	if refs[1] != (VisualizationRef{Path: "/tmp/sess/visualizations/graph.svg"}) {
		t.Fatalf("refs[1] = %+v", refs[1])
	}
	if !strings.Contains(clean, "in-code-fence.html") {
		t.Fatalf("directive inside Markdown code fence was stripped:\n%s", clean)
	}
	if strings.Contains(clean, "perf.html") || strings.Contains(clean, "graph.svg") {
		t.Fatalf("extracted directives remained in prose:\n%s", clean)
	}

	malformed := []string{
		`::persona-visual{file="relative/a.html"}`,
		`::persona-visual{file="/tmp/a.txt"}`,
		`::persona-visual{file="/tmp/a.html" mode="narrow"}`,
		`::persona-visual{file="/tmp/a.html" unknown="1"}`,
		`::persona-visual{file="/tmp/a.html" file="/tmp/b.html"}`,
		`::persona-visual{file="/tmp/a.html" title="` + strings.Repeat("a", 257) + `"}`,
		`inline ::persona-visual{file="/tmp/a.html"}`,
	}
	for _, line := range malformed {
		gotClean, gotRefs := SplitVisualizations(line)
		if gotRefs != nil || gotClean != line {
			t.Errorf("malformed %q -> clean=%q refs=%+v", line, gotClean, gotRefs)
		}
	}
}
