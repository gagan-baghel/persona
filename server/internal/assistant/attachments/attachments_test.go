package attachments

import (
	"strings"
	"testing"
)

// The tools take only absolute paths, at most attachmentsMost, repeats dropped.
func TestCleanAttachments(t *testing.T) {
	got, err := Clean([]string{" /a.png ", "/a.png", "~/b.txt"})
	if err != nil || len(got) != 2 || got[0] != "/a.png" || got[1] != "~/b.txt" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := Clean([]string{"notes.txt"}); err == nil {
		t.Fatal("a relative path should be refused")
	}
	many := make([]string, attachmentsMost+1)
	for i := range many {
		many[i] = "/f" + string(rune('a'+i))
	}
	if _, err := Clean(many); err == nil {
		t.Fatal("too many should be refused")
	}
}

func TestWindowsAttachmentRulesPreserveDirectoryAndTextBoundaries(t *testing.T) {
	r := attachmentRules{
		home:    `C:\Users\example`,
		uploads: "C:/Users/example/.persona/uploads/",
		self:    "conv1",
		said:    func() string { return `See E:/tmp/exact.jpg and ~\docs\report.txt and \\server\share\scan.jpg.bak` },
	}
	for _, allowed := range []string{
		`c:/Users/example/.persona/uploads//photo.jpg`, `\\server\share\conv1\images\photo.jpg`,
		`E:\tmp\exact.jpg`, `C:\Users\example\docs\report.txt`, `~/docs/report.txt`, `\\server\share\scan.jpg.bak`,
	} {
		if !r.given(allowed) {
			t.Errorf("attachment rules refused %q", allowed)
		}
	}
	for _, bad := range []string{
		`C:\Users\example\.persona\uploads-other\photo.jpg`, `\\server\share\conv2\images\photo.jpg`,
		`\\server\share\conv1\images\..\photo.jpg`, `~\docs\..\report.txt`,
		`\\server\share\scan.jpg`, `E:\tmp\exact`, `/tmp/exact.jpg`,
	} {
		if r.given(bad) {
			t.Errorf("attachment rules accepted %q", bad)
		}
	}
	if got := r.resolve(`~\docs/report.txt`); got != `C:\Users\example\docs\report.txt` {
		t.Errorf("resolved Windows home path = %q", got)
	}
	if got := r.resolve(`\\server\share\folder//photo.jpg`); got != `\\server\share\folder\photo.jpg` {
		t.Errorf("resolved UNC path = %q", got)
	}
	unix := attachmentRules{home: "/home/example", said: func() string { return `~\docs\report.txt` }}
	if unix.given("/home/example/docs/report.txt") {
		t.Error("a POSIX filename containing a backslash must not authorize a different file")
	}
}

func TestCleanAttachmentsRejectsRootDotTraversalAndNul(t *testing.T) {
	for _, bad := range []string{
		"/",
		"/.",
		"~",
		"~/",
		"~/.",
		"/tmp/",
		"/tmp/.",
		"/tmp/./a.txt",
		"/tmp/../etc/passwd",
		"~/docs/../../etc/passwd",
		"/tmp/bad\x00file.txt",
		`~/a\..\b`,
		`~/a\.\b`,
	} {
		if _, err := Clean([]string{bad}); err == nil {
			t.Errorf("cleanAttachments accepted unsafe path %q", bad)
		}
	}
	// Legitimate dotfiles remain allowed.
	if got, err := Clean([]string{"/home/me/.env", "~/.bashrc"}); err != nil || len(got) != 2 {
		t.Fatalf("cleanAttachments rejected valid dotfiles: got=%v err=%v", got, err)
	}
}

func TestWithAttachmentsDeterministicSinglePassAndCJKDelimiters(t *testing.T) {
	h := Handed{
		Copied: true,
		Files:  []string{"/dest/a", "/dest/a-bak"},
		moved: map[string]string{
			"":           "/ignored",
			"/tmp/a":     "/dest/a",
			"/tmp/a.bak": "/dest/a-bak",
		},
	}
	in := "Check /tmp/a and /tmp/a.bak and /tmp/a.other. 请看【/tmp/a】和「/tmp/a」以及：/tmp/a：说明 /Users/张三/tmp/a /tmp/a备份"
	got := With(in, h)
	wantPrefix := "Check /dest/a and /dest/a-bak and /tmp/a.other. 请看【/dest/a】和「/dest/a」以及：/dest/a：说明 /Users/张三/tmp/a /tmp/a备份"
	if !strings.HasPrefix(got, wantPrefix) {
		t.Fatalf("withAttachments corrupted boundary or CJK delimiters:\ngot:  %q\nwant: %q", got, wantPrefix)
	}

	// Single-pass guarantee: chained mappings A->B and B->C must NOT double-replace A into C.
	chained := Handed{
		Copied: true,
		Files:  []string{"/tmp/b", "/tmp/c"},
		moved: map[string]string{
			"/tmp/a": "/tmp/b",
			"/tmp/b": "/tmp/c",
		},
	}
	gotChained := With("First /tmp/a then /tmp/b.", chained)
	wantChained := "First /tmp/b then /tmp/c."
	if !strings.HasPrefix(gotChained, wantChained) {
		t.Fatalf("withAttachments double-replaced chained path:\ngot:  %q\nwant: %q", gotChained, wantChained)
	}
}

func TestAttachmentPathDelimitersMatchOriginalPunctuation(t *testing.T) {
	for _, delimiter := range []string{" ", "（", "：", "，", "、", "\""} {
		for _, ending := range []string{" ", "）", "，", "。", "；", "、", "\""} {
			got := textPath.FindAllStringSubmatch("file"+delimiter+"/tmp/upload.txt"+ending+"next", -1)
			if len(got) != 1 || len(got[0]) != 2 || got[0][1] != "/tmp/upload.txt" {
				t.Fatalf("delimiters %q %q: %v", delimiter, ending, got)
			}
		}
	}
}

// The rules alone, with no Service: ~/ and the computer's home match each other both ways but not as a prefix, an
// empty home matches no ~, and saved refuses a conversation that is not one name, and a bare directory. The root's
// TestCheckAttachmentsBoundariesCJKHomeAndSavedValidation holds checkAttachments to the paths the user wrote.
func TestAttachmentRulesHomeAndSavedValidation(t *testing.T) {
	// Bidirectional ~/ <-> r.home matching and empty-home safety.
	rHome := attachmentRules{
		home:    "/home/me",
		uploads: "/home/me/.persona/uploads/",
		self:    "conv1",
		said:    func() string { return "请看 ~/docs/a.pdf 和 /home/me/docs/b.pdf" },
	}
	if !rHome.given("/home/me/docs/a.pdf") {
		t.Error("expected /home/me/docs/a.pdf to match user's ~/docs/a.pdf")
	}
	if !rHome.given("~/docs/b.pdf") {
		t.Error("expected ~/docs/b.pdf to match user's /home/me/docs/b.pdf")
	}
	if rHome.given("/home/me/docs/a") || rHome.given("~/docs/b") {
		t.Error("prefix path should not match via ~/ <-> r.home")
	}

	rNoHome := attachmentRules{
		self: "conv1",
		said: func() string { return "好的 ~" },
	}
	if rNoHome.given("~/.") || rNoHome.given("~") {
		t.Error("empty home with ~/./~ must not match '好的 ~'")
	}

	// saved() must reject invalid r.self and directory-only paths.
	for _, badSelf := range []string{"", ".", "..", "a/b", `a\b`} {
		rBad := attachmentRules{self: badSelf, said: func() string { return "" }}
		if rBad.saved("/tmp/" + badSelf + "/images/1.png") {
			t.Errorf("saved() accepted invalid self=%q", badSelf)
		}
	}
	if rHome.saved("/home/me/.persona/uploads/") || rHome.saved("/tmp/conv1/images/") {
		t.Error("saved() accepted bare directory path")
	}
}
