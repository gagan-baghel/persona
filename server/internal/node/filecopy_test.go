package node

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestCopyIntoAFolder(t *testing.T) {
	n, home := testNode(t)
	makeFile(t, filepath.Join(home, "proj", "a.txt"), "a")
	makeFile(t, filepath.Join(home, "proj", "src", "b.go"), "package b")
	makeFile(t, filepath.Join(home, "proj", "src", "id_rsa"), "secret")
	if err := os.Chmod(filepath.Join(home, "proj", "src", "b.go"), 0o751); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink("b.go", filepath.Join(home, "proj", "src", "link")); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(home, "dest"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/proj/a.txt", "~/proj/src"}, "dir": "~/dest"})
	if err != nil {
		t.Fatal(err)
	}
	copied := out["copied"].([]any)
	if len(copied) != 2 || copied[1].(map[string]any)["to"] != "~/dest/src" {
		t.Fatalf("copied %v", copied)
	}
	if b, _ := os.ReadFile(filepath.Join(home, "dest", "src", "b.go")); string(b) != "package b" {
		t.Fatalf("b.go holds %q", b)
	}
	if st, _ := os.Stat(filepath.Join(home, "dest", "src", "b.go")); runtime.GOOS != "windows" && st.Mode().Perm() != 0o751 {
		t.Fatalf("mode %o, want 751", st.Mode().Perm())
	}
	if _, err := os.Lstat(filepath.Join(home, "dest", "src", "id_rsa")); !os.IsNotExist(err) {
		t.Fatal("a key was copied")
	}
	if runtime.GOOS != "windows" {
		if target, err := os.Readlink(filepath.Join(home, "dest", "src", "link")); err != nil || target != "b.go" {
			t.Fatalf("the link is %q, %v", target, err)
		}
	}
	// The originals stay.
	if _, err := os.Stat(filepath.Join(home, "proj", "src", "b.go")); err != nil {
		t.Fatal("the source went away")
	}

	// A taken name: refused before anything is copied, unless keep or replace.
	makeFile(t, filepath.Join(home, "proj", "c.txt"), "c")
	_, err = makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/proj/c.txt", "~/proj/a.txt"}, "dir": "~/dest"})
	wantCode(t, err, proto.CodeExists)
	if _, err := os.Stat(filepath.Join(home, "dest", "c.txt")); !os.IsNotExist(err) {
		t.Fatal("part of a refused copy was made")
	}
	out, err = makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/proj/a.txt"}, "dir": "~/dest", "conflict": "keep"})
	if err != nil || out["copied"].([]any)[0].(map[string]any)["to"] != "~/dest/a 2.txt" {
		t.Fatalf("keep = %v, %v", out, err)
	}
	skipOnRecycleBin(t)
	makeFile(t, filepath.Join(home, "proj", "a.txt"), "new a")
	if _, err := makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/proj/a.txt"}, "dir": "~/dest", "conflict": "replace"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(home, "dest", "a.txt")); string(b) != "new a" {
		t.Fatalf("replace left %q", b)
	}
	// A folder is never replaced.
	_, err = makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/proj/src"}, "dir": "~/dest", "conflict": "replace"})
	wantCode(t, err, proto.CodeExists)
}

func TestDuplicateAndLimits(t *testing.T) {
	n, home := testNode(t)
	makeFile(t, filepath.Join(home, "proj", "notes.md"), "n")
	makeFile(t, filepath.Join(home, "proj", "sub", "x"), "x")
	out, err := makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/proj/notes.md", "~/proj/sub"}, "dir": "~/proj", "conflict": "keep"})
	if err != nil {
		t.Fatal(err)
	}
	got := out["copied"].([]any)
	if got[0].(map[string]any)["to"] != "~/proj/notes 2.md" || got[1].(map[string]any)["to"] != "~/proj/sub 2" {
		t.Fatalf("duplicates named %v", got)
	}
	if b, _ := os.ReadFile(filepath.Join(home, "proj", "sub 2", "x")); string(b) != "x" {
		t.Fatal("the folder's copy is not whole")
	}
	_, err = makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/proj"}, "dir": "~/proj/sub", "conflict": "keep"})
	if err == nil {
		t.Fatal("a folder was copied into itself")
	}
	if err := os.MkdirAll(filepath.Join(home, "Library"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/proj/notes.md"}, "dir": "~/Library"})
	wantCode(t, err, proto.CodeReadOnly)
	_, err = makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/proj/nope"}, "dir": "~/proj"})
	wantCode(t, err, proto.CodeNotFound)
}

func TestCopyOneDoesNotDestroyPreExistingDestinationOnCollision(t *testing.T) {
	n, home := testNode(t)
	makeFile(t, filepath.Join(home, "proj", "a.txt"), "new-a")
	makeFile(t, filepath.Join(home, "proj", "dir", "inside.txt"), "new-dir")
	if err := os.MkdirAll(filepath.Join(home, "dest"), 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Concurrent file created at dest/a.txt before copyTree must survive intact and return CodeExists.
	destFile := filepath.Join(home, "dest", "a.txt")
	n.copyBeforeTreeHook = func() {
		makeFile(t, destFile, "precious-existing-file")
	}
	t.Cleanup(func() { n.copyBeforeTreeHook = nil })
	_, err := makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/proj/a.txt"}, "dir": "~/dest"})
	wantCode(t, err, proto.CodeExists)
	if got, rerr := os.ReadFile(destFile); rerr != nil || string(got) != "precious-existing-file" {
		t.Fatalf("colliding file was destroyed or altered: got=%q err=%v", string(got), rerr)
	}

	// 2. Concurrent directory tree created at dest/dir before copyTree must survive intact and return CodeExists.
	destDir := filepath.Join(home, "dest", "dir")
	n.copyBeforeTreeHook = func() {
		makeFile(t, filepath.Join(destDir, "keep.txt"), "precious-existing-dir")
	}
	_, err = makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/proj/dir"}, "dir": "~/dest"})
	wantCode(t, err, proto.CodeExists)
	if got, rerr := os.ReadFile(filepath.Join(destDir, "keep.txt")); rerr != nil || string(got) != "precious-existing-dir" {
		t.Fatalf("colliding directory tree was destroyed or altered: got=%q err=%v", string(got), rerr)
	}

	// 3. Symlink copy collision must preserve pre-existing destination and return CodeExists.
	if runtime.GOOS != "windows" {
		srcLink := filepath.Join(home, "proj", "slink")
		if err := os.Symlink("a.txt", srcLink); err != nil {
			t.Fatal(err)
		}
		destLink := filepath.Join(home, "dest", "slink")
		n.copyBeforeTreeHook = func() {
			makeFile(t, destLink, "precious-before-symlink")
		}
		_, err = makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/proj/slink"}, "dir": "~/dest"})
		wantCode(t, err, proto.CodeExists)
		if got, rerr := os.ReadFile(destLink); rerr != nil || string(got) != "precious-before-symlink" {
			t.Fatalf("colliding entry before symlink was destroyed: got=%q err=%v", string(got), rerr)
		}
	}

	// 4. conflict=keep retries onto the next free suffix when a concurrent writer takes the candidate name.
	keepTaken := filepath.Join(home, "dest", "a 2.txt")
	once := false
	n.copyBeforeTreeHook = func() {
		if !once {
			once = true
			makeFile(t, keepTaken, "racer-took-2")
		}
	}
	out, err := makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/proj/a.txt"}, "dir": "~/dest", "conflict": "keep"})
	if err != nil {
		t.Fatalf("conflict=keep retry failed: %v", err)
	}
	if out["copied"].([]any)[0].(map[string]any)["to"] != "~/dest/a 3.txt" {
		t.Fatalf("conflict=keep did not advance past collision: %v", out)
	}
	if got, rerr := os.ReadFile(keepTaken); rerr != nil || string(got) != "racer-took-2" {
		t.Fatalf("conflict=keep destroyed colliding a 2.txt: got=%q err=%v", string(got), rerr)
	}
	if got, rerr := os.ReadFile(filepath.Join(home, "dest", "a 3.txt")); rerr != nil || string(got) != "new-a" {
		t.Fatalf("conflict=keep a 3.txt content mismatch: got=%q err=%v", string(got), rerr)
	}

	// 5. conflict=replace concurrent collision after toTrash preserves the racer's file and returns CodeExists + trash_id.
	if runtime.GOOS != "windows" {
		t.Setenv("XDG_DATA_HOME", "")
		makeFile(t, filepath.Join(home, "dest", "rep.txt"), "original-rep")
		makeFile(t, filepath.Join(home, "proj", "rep.txt"), "new-rep")
		n.copyBeforeTreeHook = func() {
			makeFile(t, filepath.Join(home, "dest", "rep.txt"), "racer-rep")
		}
		_, err = makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/proj/rep.txt"}, "dir": "~/dest", "conflict": "replace"})
		wantCode(t, err, proto.CodeExists)
		var rerr *rpc.Error
		if !errors.As(err, &rerr) {
			t.Fatalf("expected *rpc.Error with trash metadata, got %T: %v", err, err)
		}
		var payload struct {
			Name    string `json:"name"`
			Trashed []struct {
				Path    string `json:"path"`
				TrashID string `json:"trash_id"`
			} `json:"trashed"`
		}
		if uerr := json.Unmarshal(rerr.Data, &payload); uerr != nil || len(payload.Trashed) != 1 || payload.Trashed[0].TrashID == "" {
			t.Fatalf("expected trashed[0].trash_id in CodeExists Data, got raw=%s err=%v", string(rerr.Data), uerr)
		}
		if got, rerr := os.ReadFile(filepath.Join(home, "dest", "rep.txt")); rerr != nil || string(got) != "racer-rep" {
			t.Fatalf("conflict=replace destroyed racer file: got=%q err=%v", string(got), rerr)
		}
	}

	// 6. A pre-creation error (e.g. context.Canceled) when destination concurrently appears must NOT be misclassified as CodeExists,
	// and must leave the concurrently created destination intact.
	cancelFile := filepath.Join(home, "proj", "cancel.txt")
	makeFile(t, cancelFile, "src-cancel")
	cancelDest := filepath.Join(home, "dest", "cancel.txt")
	cancelCtx, cancel := context.WithCancel(context.Background())
	n.copyBeforeTreeHook = func() {
		makeFile(t, cancelDest, "racer-cancel")
		cancel()
	}
	rawCancel, _ := json.Marshal(map[string]any{"paths": []string{"~/proj/cancel.txt"}, "dir": "~/dest"})
	_, err = n.fileMake(cancelCtx, "file.copy", rawCancel)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on pre-creation cancellation with concurrent dest, got: %v", err)
	}
	if got, rerr := os.ReadFile(cancelDest); rerr != nil || string(got) != "racer-cancel" {
		t.Fatalf("cancelled copy modified concurrent destination: got=%q err=%v", string(got), rerr)
	}

	// 7. Rollback of a partially copied directory containing a read-only (0555) subdirectory removes the entire created tree.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		n.copyBeforeTreeHook = nil
		roTree := filepath.Join(home, "proj", "rotree")
		roSub := filepath.Join(roTree, "01-ro")
		makeFile(t, filepath.Join(roSub, "inner.txt"), "inner")
		makeFile(t, filepath.Join(roTree, "99-big.txt"), strings.Repeat("z", 64*1024))
		if err := os.Chmod(roSub, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roSub, 0o755) })
		roCtx, roCancel := context.WithCancel(context.Background())
		writes := 0
		sawRODir := false
		fileOperationAfterWrite = func() {
			writes++
			if writes >= 2 {
				if st, serr := os.Stat(filepath.Join(home, "dest", "rotree", "01-ro")); serr == nil && st.Mode().Perm() == 0o555 {
					sawRODir = true
				}
				roCancel()
			}
		}
		t.Cleanup(func() { fileOperationAfterWrite = nil })
		rawRO, _ := json.Marshal(map[string]any{"paths": []string{"~/proj/rotree"}, "dir": "~/dest"})
		_, err = n.fileMake(roCtx, "file.copy", rawRO)
		fileOperationAfterWrite = nil
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled during rotree copy, got: %v", err)
		}
		if !sawRODir {
			t.Fatal("test setup: dest/rotree/01-ro was not created with mode 0555 before cancellation")
		}
		if _, serr := os.Lstat(filepath.Join(home, "dest", "rotree")); !os.IsNotExist(serr) {
			t.Fatalf("rollback left partially copied 0555 directory tree behind: %v", serr)
		}
	}
	n.copyBeforeTreeHook = nil

	// 8. Deeply nested directory tree copies in O(1) directory file descriptors without EMFILE.
	if runtime.GOOS != "windows" {
		deepRoot := filepath.Join(home, "proj", "deep")
		cur := deepRoot
		const depth = 150
		for range depth {
			cur = filepath.Join(cur, "d")
		}
		makeFile(t, filepath.Join(cur, "leaf.txt"), "deep-leaf")
		if _, err := makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/proj/deep"}, "dir": "~/dest"}); err != nil {
			t.Fatalf("deep directory copy failed: %v", err)
		}
		dstLeaf := filepath.Join(home, "dest", "deep")
		for range depth {
			dstLeaf = filepath.Join(dstLeaf, "d")
		}
		if got, rerr := os.ReadFile(filepath.Join(dstLeaf, "leaf.txt")); rerr != nil || string(got) != "deep-leaf" {
			t.Fatalf("deep leaf content mismatch: got=%q err=%v", string(got), rerr)
		}
	}
}

func TestCopyAndMoveSameInodeCaseInsensitiveSelfGuards(t *testing.T) {
	skipOnRecycleBin(t)
	n, home := writeNode(t)

	// Probe whether the test filesystem is case-insensitive (macOS APFS, Windows NTFS, etc.).
	upperDir := filepath.Join(home, "CaseProj")
	makeFile(t, filepath.Join(upperDir, "Sub", "a.txt"), "hello")
	lowerDir := filepath.Join(home, "caseproj")
	stUpper, errU := os.Stat(upperDir)
	stLower, errL := os.Stat(lowerDir)
	if errU != nil || errL != nil || !os.SameFile(stUpper, stLower) {
		t.Skip("filesystem is case-sensitive")
	}

	// 1. file.copy must refuse copying ~/caseproj into ~/CaseProj/Sub (descendant with different casing).
	if _, err := makeCall(t, n, "file.copy", map[string]any{
		"paths": []string{"~/caseproj"},
		"dir":   "~/CaseProj/Sub",
	}); err == nil || !strings.Contains(err.Error(), "can't be copied into itself") {
		t.Fatalf("expected self-copy refusal for case-mismatched descendant, got: %v", err)
	}

	// 2. file.copy must refuse copying ~/caseproj into ~/CaseProj (same dir with different casing, even with conflict=keep).
	if _, err := makeCall(t, n, "file.copy", map[string]any{
		"paths":    []string{"~/caseproj"},
		"dir":      "~/CaseProj",
		"conflict": proto.UploadConflictKeep,
	}); err == nil || !strings.Contains(err.Error(), "can't be copied into itself") {
		t.Fatalf("expected self-copy refusal for case-mismatched same dir, got: %v", err)
	}

	// 3. file.copy with conflict=replace on ~/CaseProj/Sub/a.txt into ~/caseproj/sub must return CodeExists
	// without trashing or disturbing the source file.
	_, err := makeCall(t, n, "file.copy", map[string]any{
		"paths":    []string{"~/CaseProj/Sub/a.txt"},
		"dir":      "~/caseproj/sub",
		"conflict": proto.UploadConflictReplace,
	})
	wantCode(t, err, proto.CodeExists)
	if got, rerr := os.ReadFile(filepath.Join(upperDir, "Sub", "a.txt")); rerr != nil || string(got) != "hello" {
		t.Fatalf("self-replace copy damaged source file: got=%q err=%v", string(got), rerr)
	}

	// 4. file.move must refuse moving ~/caseproj into ~/CaseProj/Sub (descendant with different casing).
	if _, err := editCall(t, n, "file.move", map[string]any{
		"paths": []string{"~/caseproj"},
		"dir":   "~/CaseProj/Sub",
	}); err == nil || !strings.Contains(err.Error(), "can't be moved into itself") {
		t.Fatalf("expected self-move refusal for case-mismatched descendant, got: %v", err)
	}

	// 5. file.move of ~/CaseProj/Sub/a.txt into ~/caseproj/sub (same directory with different casing)
	// must be treated as an already-there no-op for both default conflict and conflict=replace.
	if _, err := editCall(t, n, "file.move", map[string]any{
		"paths": []string{"~/CaseProj/Sub/a.txt"},
		"dir":   "~/caseproj/sub",
	}); err != nil {
		t.Fatalf("same-dir case-mismatched move (default conflict) failed: %v", err)
	}
	if _, err := editCall(t, n, "file.move", map[string]any{
		"paths":    []string{"~/CaseProj/Sub/a.txt"},
		"dir":      "~/caseproj/sub",
		"conflict": proto.UploadConflictReplace,
	}); err != nil {
		t.Fatalf("same-dir case-mismatched move (conflict=replace) failed: %v", err)
	}
	if got, rerr := os.ReadFile(filepath.Join(upperDir, "Sub", "a.txt")); rerr != nil || string(got) != "hello" {
		t.Fatalf("same-dir case-mismatched move damaged source file: got=%q err=%v", string(got), rerr)
	}
}

func TestDirIsSameOrSubdirAndSameDir(t *testing.T) {
	base := t.TempDir()
	proj := filepath.Join(base, "proj")
	sub := filepath.Join(proj, "sub", "deep")
	sibling := filepath.Join(base, "proj2")
	for _, d := range []string{sub, sibling} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	projInfo, err := os.Lstat(proj)
	if err != nil {
		t.Fatal(err)
	}

	if !dirIsSameOrSubdir(proj, proj, projInfo) {
		t.Fatal("expected dirIsSameOrSubdir to match exact directory")
	}
	if !dirIsSameOrSubdir(sub, proj, projInfo) {
		t.Fatal("expected dirIsSameOrSubdir to match nested descendant")
	}
	if dirIsSameOrSubdir(sibling, proj, projInfo) {
		t.Fatal("expected dirIsSameOrSubdir to reject prefix-sharing sibling directory")
	}
	if !isSameOrSubdir(`C:\Users\sub`, `C:\`, '\\') {
		t.Fatal("expected isSameOrSubdir to match Windows drive root")
	}
	if !sameRealDir(proj, proj) || sameRealDir(proj, sibling) {
		t.Fatal("sameRealDir failed basic directory equality check")
	}

	// Symlink alias exercises the os.SameFile path even on case-sensitive Linux filesystems.
	if runtime.GOOS != "windows" {
		alias := filepath.Join(base, "alias")
		if err := os.Symlink(proj, alias); err != nil {
			t.Fatal(err)
		}
		if !sameRealDir(proj, alias) {
			t.Fatal("expected sameRealDir to recognize symlinked directory alias via os.SameFile")
		}
		if !dirIsSameOrSubdir(filepath.Join(alias, "sub", "deep"), proj, projInfo) {
			t.Fatal("expected dirIsSameOrSubdir to recognize descendant reached via aliased ancestor")
		}
	}

	// Cross-directory hard-link copy with conflict=replace must remain allowed (only same-dir self-replace is blocked).
	if runtime.GOOS != "windows" {
		skipOnRecycleBin(t)
		n, home := writeNode(t)
		src := filepath.Join(home, "dirA", "shared.txt")
		dstDir := filepath.Join(home, "dirB")
		makeFile(t, src, "hardlink-body")
		if err := os.MkdirAll(dstDir, 0o755); err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(dstDir, "shared.txt")
		if err := os.Link(src, dst); err != nil {
			t.Fatal(err)
		}
		if _, err := makeCall(t, n, "file.copy", map[string]any{
			"paths":    []string{"~/dirA/shared.txt"},
			"dir":      "~/dirB",
			"conflict": proto.UploadConflictReplace,
		}); err != nil {
			t.Fatalf("cross-directory hard-link replace copy unexpectedly failed: %v", err)
		}
		if got, rerr := os.ReadFile(dst); rerr != nil || string(got) != "hardlink-body" {
			t.Fatalf("replaced hard-link destination mismatch: got=%q err=%v", string(got), rerr)
		}
		if got, rerr := os.ReadFile(src); rerr != nil || string(got) != "hardlink-body" {
			t.Fatalf("source hard-link damaged: got=%q err=%v", string(got), rerr)
		}
	}
}
