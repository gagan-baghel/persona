package nodekit_test

import (
	"archive/zip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/node"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

const (
	rpcFsList          = "fs.list"
	rpcFsStat          = "fs.stat"
	rpcFsFind          = "fs.find"
	rpcFileRead        = "file.read"
	rpcFileChunk       = "file.chunk"
	rpcFileWrite       = "file.write"
	rpcFileMkdir       = "file.mkdir"
	rpcFileChmod       = "file.chmod"
	rpcFileCopy        = "file.copy"
	rpcFileZip         = "file.zip"
	rpcFileRename      = "file.rename"
	rpcFileMove        = "file.move"
	rpcFileTrash       = "file.trash"
	rpcFileRestore     = "file.restore"
	rpcFileUploadBegin = "file.upload.begin"
	rpcFileUploadChunk = "file.upload.chunk"
	rpcFileUploadEnd   = "file.upload.end"
)

func startNodeFileRPCPeer(t *testing.T) (*rpc.Peer, string) {
	t.Helper()
	home := t.TempDir()
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
	}
	t.Setenv("PATH", os.Getenv("PATH"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	n, err := node.New("test")
	if err != nil {
		t.Fatalf("node.New: %v", err)
	}

	hubIn, nodeOut := io.Pipe()
	nodeIn, hubOut := io.Pipe()
	clientPeer := rpc.New("test-client", hubOut)
	clientPeer.OnRequest = func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
		return map[string]any{}, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	nodeDone := make(chan struct{})
	clientDone := make(chan struct{})
	go func() {
		defer close(nodeDone)
		_ = n.Serve(ctx, nodeIn, nodeOut, nil)
	}()
	go func() {
		defer close(clientDone)
		_ = clientPeer.Serve(ctx, hubIn)
	}()
	t.Cleanup(func() {
		cancel()
		_ = hubOut.Close()
		_ = nodeOut.Close()
		<-nodeDone
		<-clientDone
	})
	return clientPeer, home
}

func requireTrailingWhitespaceFS(t *testing.T, dir string) {
	t.Helper()
	probe := filepath.Join(dir, ".ws-probe ")
	if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
		t.Skipf("filesystem does not allow trailing-space file names: %v", err)
	}
	fi, err := os.Lstat(probe)
	_ = os.Remove(probe)
	if err != nil || !strings.HasSuffix(fi.Name(), " ") {
		t.Skip("filesystem does not preserve trailing-space file names")
	}
}

func makeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fileText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %q: %v", path, err)
	}
	return string(b)
}

func notThere(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("expected %q to be absent, err=%v", path, err)
	}
}

func rpcCallMap(t *testing.T, peer *rpc.Peer, method string, params any) (map[string]any, error) {
	t.Helper()
	var out map[string]any
	err := peer.Call(context.Background(), method, params, &out)
	return out, err
}

// A file or folder name may legally end in whitespace on filesystems that allow it. Real RPC file actions must keep
// exact path bytes and act only on the named entry or destination folder, never on a trimmed neighbor (#4567).
func TestFileActionsTrailingWhitespaceRPC(t *testing.T) {
	peer, home := startNodeFileRPCPeer(t)
	proj := filepath.Join(home, "proj")
	requireTrailingWhitespaceFS(t, proj)

	// Isolated fixtures: ordinary control, ASCII trailing space, and NBSP trailing whitespace.
	plainCtrl := filepath.Join(proj, "plain.txt")
	plainASCII := filepath.Join(proj, "report")
	spacedASCII := filepath.Join(proj, "report ")
	plainNBSP := filepath.Join(proj, "note")
	spacedNBSP := filepath.Join(proj, "note\u00a0")
	makeFile(t, plainCtrl, "ordinary")
	makeFile(t, plainASCII, "plain")
	makeFile(t, spacedASCII, "spaced-ascii-content")
	makeFile(t, plainNBSP, "plain-nbsp")
	makeFile(t, spacedNBSP, "spaced-nbsp-content")

	// 1. fs.list must return both exact names side by side.
	var listed struct {
		Path    string          `json:"path"`
		Entries []node.DirEntry `json:"entries"`
	}
	if err := peer.Call(context.Background(), rpcFsList, map[string]any{"path": "~/proj"}, &listed); err != nil {
		t.Fatalf("fs.list ~/proj: %v", err)
	}
	names := make([]string, 0, len(listed.Entries))
	for _, e := range listed.Entries {
		names = append(names, e.Name)
	}
	for _, want := range []string{"plain.txt", "report", "report ", "note", "note\u00a0"} {
		if !slices.Contains(names, want) {
			t.Fatalf("fs.list entries %q missing %q", names, want)
		}
	}

	// 2. Ordinary-name control passes.
	var ctrlRead node.FileContent
	if err := peer.Call(context.Background(), rpcFileRead, map[string]any{"path": "~/proj/plain.txt"}, &ctrlRead); err != nil {
		t.Fatalf("read ordinary control: %v", err)
	}
	if ctrlRead.Text != "ordinary" {
		t.Fatalf("read ordinary control got %q, want %q", ctrlRead.Text, "ordinary")
	}

	// 3. file.read: ASCII space and NBSP read the exact spaced files without touching plain neighbors.
	var readASCII node.FileContent
	if err := peer.Call(context.Background(), rpcFileRead, map[string]any{"path": "~/proj/report "}, &readASCII); err != nil {
		t.Fatalf("file.read spaced ASCII: %v", err)
	}
	if readASCII.Text != "spaced-ascii-content" {
		t.Fatalf("read spaced got %q, want %q", readASCII.Text, "spaced-ascii-content")
	}
	var readNBSP node.FileContent
	if err := peer.Call(context.Background(), rpcFileRead, map[string]any{"path": "~/proj/note\u00a0"}, &readNBSP); err != nil {
		t.Fatalf("file.read spaced NBSP: %v", err)
	}
	if readNBSP.Text != "spaced-nbsp-content" {
		t.Fatalf("read NBSP got %q, want %q", readNBSP.Text, "spaced-nbsp-content")
	}
	if fileText(t, plainASCII) != "plain" || fileText(t, plainNBSP) != "plain-nbsp" {
		t.Fatal("reading spaced files altered plain neighbors")
	}

	// 4. fs.stat (plain and detail) and file.chunk resolve the spaced entry's own metadata and bytes.
	for _, detail := range []bool{false, true} {
		var stRes struct {
			Stats []node.PathStat `json:"stats"`
		}
		if err := peer.Call(context.Background(), rpcFsStat, map[string]any{
			"paths":  []string{"~/proj/report", "~/proj/report "},
			"detail": detail,
		}, &stRes); err != nil {
			t.Fatalf("fs.stat (detail=%v): %v", detail, err)
		}
		if len(stRes.Stats) != 2 {
			t.Fatalf("fs.stat (detail=%v) len=%d", detail, len(stRes.Stats))
		}
		if stRes.Stats[0].Size != int64(len("plain")) || stRes.Stats[1].Size != int64(len("spaced-ascii-content")) {
			t.Fatalf("fs.stat (detail=%v) sizes=%d,%d want %d,%d",
				detail, stRes.Stats[0].Size, stRes.Stats[1].Size, len("plain"), len("spaced-ascii-content"))
		}
	}
	var chunk proto.FileChunk
	if err := peer.Call(context.Background(), rpcFileChunk, proto.FileChunkRequest{
		Path: "~/proj/report ", Offset: 0, Length: 64,
	}, &chunk); err != nil {
		t.Fatalf("file.chunk spaced: %v", err)
	}
	if string(chunk.Data) != "spaced-ascii-content" {
		t.Fatalf("file.chunk spaced got %q, want %q", string(chunk.Data), "spaced-ascii-content")
	}

	// 5. file.write (update existing): updates only the spaced entry, leaving plain untouched.
	updated := "spaced-updated"
	var wRes struct {
		Path string `json:"path"`
	}
	if err := peer.Call(context.Background(), rpcFileWrite, map[string]any{
		"path": "~/proj/report ", "text": updated, "force": true,
	}, &wRes); err != nil {
		t.Fatalf("file.write existing spaced: %v", err)
	}
	if wRes.Path != "~/proj/report " {
		t.Fatalf("file.write returned path %q, want %q", wRes.Path, "~/proj/report ")
	}
	if fileText(t, spacedASCII) != updated || fileText(t, plainASCII) != "plain" {
		t.Fatalf("file.write touched wrong entry: spaced=%q plain=%q", fileText(t, spacedASCII), fileText(t, plainASCII))
	}

	// 6. file.chmod: changes mode only on the spaced entry.
	if runtime.GOOS != "windows" {
		if err := os.Chmod(plainASCII, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(spacedASCII, 0o644); err != nil {
			t.Fatal(err)
		}
		chmodOut, err := rpcCallMap(t, peer, rpcFileChmod, map[string]any{"path": "~/proj/report ", "mode": 0o600})
		if err != nil {
			t.Fatalf("file.chmod spaced: %v", err)
		}
		if chmodOut["path"] != "~/proj/report " {
			t.Fatalf("file.chmod returned path %v", chmodOut["path"])
		}
		stPlain, _ := os.Stat(plainASCII)
		stSpaced, _ := os.Stat(spacedASCII)
		if stSpaced.Mode().Perm() != 0o600 || stPlain.Mode().Perm() != 0o644 {
			t.Fatalf("file.chmod wrong target: plain=%o spaced=%o", stPlain.Mode().Perm(), stSpaced.Mode().Perm())
		}
	}

	// 7. Destination directories ending in whitespace (ASCII space and NBSP) beside plain ~/dest.
	destPlain := filepath.Join(home, "dest")
	destSpaced := filepath.Join(home, "dest ")
	destNBSP := filepath.Join(home, "dest\u00a0")
	for _, d := range []string{destPlain, destSpaced, destNBSP} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// 7a. file.write (create) inside spaced folder and with a trailing-space file name.
	if _, err := rpcCallMap(t, peer, rpcFileWrite, map[string]any{
		"path": "~/dest /created.txt", "text": "in-spaced-dest", "create": true,
	}); err != nil {
		t.Fatalf("file.write create in spaced dir: %v", err)
	}
	if fileText(t, filepath.Join(destSpaced, "created.txt")) != "in-spaced-dest" {
		t.Fatal("file.write create did not write into spaced destination")
	}
	notThere(t, filepath.Join(destPlain, "created.txt"))

	makeFile(t, filepath.Join(proj, "fresh"), "plain-fresh")
	if _, err := rpcCallMap(t, peer, rpcFileWrite, map[string]any{
		"path": "~/proj/fresh ", "text": "spaced-fresh", "create": true,
	}); err != nil {
		t.Fatalf("file.write create trailing-space name: %v", err)
	}
	if fileText(t, filepath.Join(proj, "fresh ")) != "spaced-fresh" || fileText(t, filepath.Join(proj, "fresh")) != "plain-fresh" {
		t.Fatal("file.write create touched wrong neighbor")
	}

	// 7b. file.mkdir inside spaced destination folder.
	if _, err := rpcCallMap(t, peer, rpcFileMkdir, map[string]any{"dir": "~/dest ", "name": "sub"}); err != nil {
		t.Fatalf("file.mkdir in spaced dir: %v", err)
	}
	if st, err := os.Stat(filepath.Join(destSpaced, "sub")); err != nil || !st.IsDir() {
		t.Fatalf("file.mkdir did not create dir in spaced destination: %v", err)
	}
	notThere(t, filepath.Join(destPlain, "sub"))

	// 7c. file.copy of spaced entry into spaced destination folder.
	copyOut, err := rpcCallMap(t, peer, rpcFileCopy, map[string]any{
		"paths": []string{"~/proj/report "}, "dir": "~/dest ",
	})
	if err != nil {
		t.Fatalf("file.copy spaced into spaced dir: %v", err)
	}
	copiedList := copyOut["copied"].([]any)
	copiedEntry := copiedList[0].(map[string]any)
	if copiedEntry["from"] != "~/proj/report " || copiedEntry["to"] != "~/dest /report " {
		t.Fatalf("file.copy reported %+v, want from=~/proj/report  to=~/dest /report ", copiedEntry)
	}
	if fileText(t, filepath.Join(destSpaced, "report ")) != updated {
		t.Fatal("file.copy copied wrong bytes or wrong destination")
	}
	notThere(t, filepath.Join(destPlain, "report"))
	notThere(t, filepath.Join(destPlain, "report "))

	// 7d. file.zip of spaced entry into spaced destination folder.
	if _, err := rpcCallMap(t, peer, rpcFileZip, map[string]any{
		"paths": []string{"~/proj/report "}, "dir": "~/dest ", "name": "pack.zip",
	}); err != nil {
		t.Fatalf("file.zip spaced into spaced dir: %v", err)
	}
	zipPath := filepath.Join(destSpaced, "pack.zip")
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open zip in spaced dir: %v", err)
	}
	if len(zr.File) != 1 || zr.File[0].Name != "report " {
		_ = zr.Close()
		t.Fatalf("zip entries = %+v, want single 'report '", zr.File)
	}
	rc, err := zr.File[0].Open()
	if err != nil {
		_ = zr.Close()
		t.Fatal(err)
	}
	zb, _ := io.ReadAll(rc)
	_ = rc.Close()
	_ = zr.Close()
	if string(zb) != updated {
		t.Fatalf("zipped content = %q, want %q", string(zb), updated)
	}
	notThere(t, filepath.Join(destPlain, "pack.zip"))

	// 7e. fs.list and fs.find on spaced destination folder inspect ~/dest , not ~/dest.
	var destListed struct {
		Path    string          `json:"path"`
		Entries []node.DirEntry `json:"entries"`
	}
	if err := peer.Call(context.Background(), rpcFsList, map[string]any{"path": "~/dest "}, &destListed); err != nil {
		t.Fatalf("fs.list ~/dest : %v", err)
	}
	if destListed.Path != destSpaced {
		t.Fatalf("fs.list ~/dest  path=%q, want %q", destListed.Path, destSpaced)
	}
	var found node.FindResult
	if err := peer.Call(context.Background(), rpcFsFind, map[string]any{"cwd": "~/dest "}, &found); err != nil {
		t.Fatalf("fs.find ~/dest : %v", err)
	}
	if !slices.Contains(found.Files, "created.txt") {
		t.Fatalf("fs.find ~/dest  files=%q missing created.txt", found.Files)
	}

	// 7f. file.upload.begin (dest=dir) targets ~/dest , not ~/dest.
	var upBegin struct {
		UploadID string `json:"upload_id"`
	}
	if err := peer.Call(context.Background(), rpcFileUploadBegin, map[string]any{
		"dest": proto.UploadDestDir, "dir": "~/dest ", "name": "uploaded.txt", "size": 2,
	}, &upBegin); err != nil {
		t.Fatalf("file.upload.begin in spaced dir: %v", err)
	}
	if _, err := rpcCallMap(t, peer, rpcFileUploadChunk, map[string]any{
		"upload_id": upBegin.UploadID, "offset": 0, "data": []byte("hi"),
	}); err != nil {
		t.Fatalf("file.upload.chunk: %v", err)
	}
	if _, err := rpcCallMap(t, peer, rpcFileUploadEnd, map[string]any{"upload_id": upBegin.UploadID}); err != nil {
		t.Fatalf("file.upload.end: %v", err)
	}
	if fileText(t, filepath.Join(destSpaced, "uploaded.txt")) != "hi" {
		t.Fatal("upload landed in wrong destination")
	}
	notThere(t, filepath.Join(destPlain, "uploaded.txt"))

	// 8. file.rename: only the spaced entries move, plain neighbors remain untouched.
	renASCII, err := rpcCallMap(t, peer, rpcFileRename, map[string]any{"path": "~/proj/report ", "name": "renamed-ascii.txt"})
	if err != nil {
		t.Fatalf("file.rename spaced ASCII: %v", err)
	}
	if renASCII["path"] != "~/proj/renamed-ascii.txt" {
		t.Fatalf("file.rename ASCII returned %v", renASCII["path"])
	}
	if fileText(t, filepath.Join(proj, "renamed-ascii.txt")) != updated || fileText(t, plainASCII) != "plain" {
		t.Fatal("file.rename ASCII touched wrong entry")
	}
	notThere(t, spacedASCII)

	renNBSP, err := rpcCallMap(t, peer, rpcFileRename, map[string]any{"path": "~/proj/note\u00a0", "name": "renamed-nbsp.txt"})
	if err != nil {
		t.Fatalf("file.rename spaced NBSP: %v", err)
	}
	if renNBSP["path"] != "~/proj/renamed-nbsp.txt" {
		t.Fatalf("file.rename NBSP returned %v", renNBSP["path"])
	}
	if fileText(t, filepath.Join(proj, "renamed-nbsp.txt")) != "spaced-nbsp-content" || fileText(t, plainNBSP) != "plain-nbsp" {
		t.Fatal("file.rename NBSP touched wrong entry")
	}
	notThere(t, spacedNBSP)

	// 9. file.move: moving into ~/dest  and ~/dest\u00a0 lands in the spaced folders, leaving ~/dest empty.
	makeFile(t, filepath.Join(proj, "move-ascii.txt"), "ma")
	makeFile(t, filepath.Join(proj, "move-nbsp.txt"), "mn")
	mvASCII, err := rpcCallMap(t, peer, rpcFileMove, map[string]any{
		"paths": []string{"~/proj/move-ascii.txt"}, "dir": "~/dest ",
	})
	if err != nil {
		t.Fatalf("file.move into ~/dest : %v", err)
	}
	mvRow := mvASCII["moved"].([]any)[0].(map[string]any)
	if mvRow["to"] != "~/dest /move-ascii.txt" {
		t.Fatalf("file.move into ~/dest  reported to=%q, want %q", mvRow["to"], "~/dest /move-ascii.txt")
	}
	if fileText(t, filepath.Join(destSpaced, "move-ascii.txt")) != "ma" {
		t.Fatal("file.move landed in wrong destination")
	}
	notThere(t, filepath.Join(destPlain, "move-ascii.txt"))

	mvNBSP, err := rpcCallMap(t, peer, rpcFileMove, map[string]any{
		"paths": []string{"~/proj/move-nbsp.txt"}, "dir": "~/dest\u00a0",
	})
	if err != nil {
		t.Fatalf("file.move into ~/dest\\u00a0: %v", err)
	}
	mvNBSPRow := mvNBSP["moved"].([]any)[0].(map[string]any)
	if mvNBSPRow["to"] != "~/dest\u00a0/move-nbsp.txt" {
		t.Fatalf("file.move into ~/dest\\u00a0 reported to=%q", mvNBSPRow["to"])
	}
	if fileText(t, filepath.Join(destNBSP, "move-nbsp.txt")) != "mn" {
		t.Fatal("file.move NBSP landed in wrong destination")
	}
	notThere(t, filepath.Join(destPlain, "move-nbsp.txt"))

	// 10. file.trash & file.restore: only the spaced entry is trashed and restored.
	if runtime.GOOS != "windows" {
		trashPlain := filepath.Join(proj, "trashme")
		trashSpaced := filepath.Join(proj, "trashme ")
		makeFile(t, trashPlain, "keep-plain")
		makeFile(t, trashSpaced, "trash-spaced")
		trOut, err := rpcCallMap(t, peer, rpcFileTrash, map[string]any{"paths": []string{"~/proj/trashme "}})
		if err != nil {
			t.Fatalf("file.trash spaced: %v", err)
		}
		notThere(t, trashSpaced)
		if fileText(t, trashPlain) != "keep-plain" {
			t.Fatal("file.trash removed plain neighbor instead of spaced entry")
		}
		trRow := trOut["trashed"].([]any)[0].(map[string]any)
		if trRow["path"] != "~/proj/trashme " {
			t.Fatalf("file.trash returned path %q", trRow["path"])
		}
		if _, err := rpcCallMap(t, peer, rpcFileRestore, map[string]any{"trash_ids": []string{trRow["trash_id"].(string)}}); err != nil {
			t.Fatalf("file.restore spaced: %v", err)
		}
		if fileText(t, trashSpaced) != "trash-spaced" || fileText(t, trashPlain) != "keep-plain" {
			t.Fatal("file.restore did not restore exact spaced entry")
		}
	}

	// 11. machine.files.* (preview, write, delete) also preserve exact trailing whitespace.
	mfPlain := filepath.Join(proj, "mf")
	mfSpaced := filepath.Join(proj, "mf ")
	makeFile(t, mfPlain, "mf-plain")
	makeFile(t, mfSpaced, "mf-spaced")
	var mfPrev proto.MachineFilePreviewResponse
	if err := peer.Call(context.Background(), proto.MethodMachineFilesPreview, proto.MachineFilePreviewRequest{
		Path: mfSpaced, Root: proj,
	}, &mfPrev); err != nil {
		t.Fatalf("machine.files.preview spaced: %v", err)
	}
	if mfPrev.Text != "mf-spaced" {
		t.Fatalf("machine.files.preview spaced got %q, want %q", mfPrev.Text, "mf-spaced")
	}
	if _, err := rpcCallMap(t, peer, proto.MethodMachineFilesWrite, proto.MachineFileWriteRequest{
		Path:             mfSpaced,
		Root:             proj,
		Text:             "mf-spaced-v2",
		ExpectedMtime:    mfPrev.ModTime,
		ExpectedSHA256:   mfPrev.SHA256,
		ExpectedRevision: mfPrev.Revision,
	}); err != nil {
		t.Fatalf("machine.files.write spaced: %v", err)
	}
	if fileText(t, mfSpaced) != "mf-spaced-v2" || fileText(t, mfPlain) != "mf-plain" {
		t.Fatal("machine.files.write touched wrong neighbor")
	}
	if _, err := rpcCallMap(t, peer, proto.MethodMachineFilesDelete, proto.MachineFileDeleteRequest{
		Path: mfSpaced, Root: proj,
	}); err != nil {
		t.Fatalf("machine.files.delete spaced: %v", err)
	}
	notThere(t, mfSpaced)
	if fileText(t, mfPlain) != "mf-plain" {
		t.Fatal("machine.files.delete removed plain neighbor")
	}
}

// Missing trailing-space neighbors must error rather than falling back to the trimmed entry; empty and whitespace-only
// inputs retain their intentional behavior (empty fs.list -> cwd, whitespace-only -> error), and pathguard stays enforced.
func TestFileActionsTrailingWhitespaceMissingNeighborAndBoundariesRPC(t *testing.T) {
	peer, home := startNodeFileRPCPeer(t)
	proj := filepath.Join(home, "proj")
	requireTrailingWhitespaceFS(t, proj)

	onlyPlain := filepath.Join(proj, "onlyplain")
	makeFile(t, onlyPlain, "untouched")
	destPlain := filepath.Join(home, "onlydest")
	if err := os.MkdirAll(destPlain, 0o755); err != nil {
		t.Fatal(err)
	}

	// Missing trailing-space file: every action must fail and leave onlyplain intact.
	missingFile := "~/proj/onlyplain "
	if _, err := rpcCallMap(t, peer, rpcFileRead, map[string]any{"path": missingFile}); err == nil {
		t.Fatal("file.read missing trailing-space file fell back to plain neighbor")
	}
	if _, err := rpcCallMap(t, peer, rpcFileChunk, proto.FileChunkRequest{Path: missingFile, Length: 16}); err == nil {
		t.Fatal("file.chunk missing trailing-space file fell back to plain neighbor")
	}
	if _, err := rpcCallMap(t, peer, rpcFileWrite, map[string]any{"path": missingFile, "text": "overwrite", "force": true}); err == nil {
		t.Fatal("file.write missing trailing-space file fell back to plain neighbor")
	}
	if _, err := rpcCallMap(t, peer, rpcFileRename, map[string]any{"path": missingFile, "name": "stolen.txt"}); err == nil {
		t.Fatal("file.rename missing trailing-space file fell back to plain neighbor")
	}
	if _, err := rpcCallMap(t, peer, rpcFileMove, map[string]any{"paths": []string{missingFile}, "dir": "~/onlydest"}); err == nil {
		t.Fatal("file.move missing trailing-space file fell back to plain neighbor")
	}
	if _, err := rpcCallMap(t, peer, rpcFileTrash, map[string]any{"paths": []string{missingFile}}); err == nil {
		t.Fatal("file.trash missing trailing-space file fell back to plain neighbor")
	}
	if _, err := rpcCallMap(t, peer, rpcFileCopy, map[string]any{"paths": []string{missingFile}, "dir": "~/onlydest"}); err == nil {
		t.Fatal("file.copy missing trailing-space file fell back to plain neighbor")
	}
	if _, err := rpcCallMap(t, peer, rpcFileZip, map[string]any{"paths": []string{missingFile}, "dir": "~/onlydest"}); err == nil {
		t.Fatal("file.zip missing trailing-space file fell back to plain neighbor")
	}
	if runtime.GOOS != "windows" {
		if _, err := rpcCallMap(t, peer, rpcFileChmod, map[string]any{"path": missingFile, "mode": 0o600}); err == nil {
			t.Fatal("file.chmod missing trailing-space file fell back to plain neighbor")
		}
	}
	if fileText(t, onlyPlain) != "untouched" {
		t.Fatalf("onlyplain was modified: %q", fileText(t, onlyPlain))
	}

	// Missing trailing-space destination dir: must fail and leave ~/onlydest empty.
	missingDest := "~/onlydest "
	if _, err := rpcCallMap(t, peer, rpcFileMove, map[string]any{"paths": []string{"~/proj/onlyplain"}, "dir": missingDest}); err == nil {
		t.Fatal("file.move into missing spaced dir fell back to ~/onlydest")
	}
	if _, err := rpcCallMap(t, peer, rpcFileCopy, map[string]any{"paths": []string{"~/proj/onlyplain"}, "dir": missingDest}); err == nil {
		t.Fatal("file.copy into missing spaced dir fell back to ~/onlydest")
	}
	if _, err := rpcCallMap(t, peer, rpcFileMkdir, map[string]any{"dir": missingDest, "name": "sub"}); err == nil {
		t.Fatal("file.mkdir into missing spaced dir fell back to ~/onlydest")
	}
	if _, err := rpcCallMap(t, peer, rpcFileWrite, map[string]any{"path": "~/onlydest /new.txt", "text": "x", "create": true}); err == nil {
		t.Fatal("file.write create into missing spaced dir fell back to ~/onlydest")
	}
	if _, err := rpcCallMap(t, peer, rpcFsList, map[string]any{"path": missingDest}); err == nil {
		t.Fatal("fs.list missing spaced dir fell back to ~/onlydest")
	}
	if _, err := rpcCallMap(t, peer, rpcFsFind, map[string]any{"cwd": missingDest}); err == nil {
		t.Fatal("fs.find missing spaced dir fell back to ~/onlydest")
	}
	if ents, err := os.ReadDir(destPlain); err != nil || len(ents) != 0 {
		t.Fatalf("onlydest was modified: ents=%d err=%v", len(ents), err)
	}

	// Intentional empty-path behavior: fs.list with path="" and cwd=proj lists proj.
	var cwdList struct {
		Path string `json:"path"`
	}
	if err := peer.Call(context.Background(), rpcFsList, map[string]any{"path": "", "cwd": proj}, &cwdList); err != nil {
		t.Fatalf("fs.list empty path with cwd failed: %v", err)
	}
	if cwdList.Path != proj {
		t.Fatalf("fs.list empty path returned %q, want %q", cwdList.Path, proj)
	}

	// Empty and whitespace-only inputs are rejected instead of resolving to cwd or a neighbor.
	for _, bad := range []string{"", " ", "   ", "\t", "\u00a0"} {
		if _, err := rpcCallMap(t, peer, rpcFileRead, map[string]any{"path": bad, "cwd": proj}); err == nil {
			t.Fatalf("file.read(%q) was accepted", bad)
		}
		if _, err := rpcCallMap(t, peer, rpcFileRename, map[string]any{"path": bad, "cwd": proj, "name": "x.txt"}); err == nil {
			t.Fatalf("file.rename(%q) was accepted", bad)
		}
		if _, err := rpcCallMap(t, peer, rpcFileMove, map[string]any{"paths": []string{bad}, "cwd": proj, "dir": "~/onlydest"}); err == nil {
			t.Fatalf("file.move(path=%q) was accepted", bad)
		}
		if _, err := rpcCallMap(t, peer, rpcFileMove, map[string]any{"paths": []string{"~/proj/onlyplain"}, "cwd": proj, "dir": bad}); err == nil {
			t.Fatalf("file.move(dir=%q) was accepted", bad)
		}
		if _, err := rpcCallMap(t, peer, rpcFileTrash, map[string]any{"paths": []string{bad}, "cwd": proj}); err == nil {
			t.Fatalf("file.trash(%q) was accepted", bad)
		}
		if _, err := rpcCallMap(t, peer, rpcFileWrite, map[string]any{"path": bad, "cwd": proj, "text": "x", "create": true}); err == nil {
			t.Fatalf("file.write(create, %q) was accepted", bad)
		}
		if _, err := rpcCallMap(t, peer, rpcFileWrite, map[string]any{"path": bad, "cwd": proj, "text": "x", "force": true}); err == nil {
			t.Fatalf("file.write(update, %q) was accepted", bad)
		}
		if _, err := rpcCallMap(t, peer, rpcFileMkdir, map[string]any{"dir": bad, "cwd": proj, "name": "sub"}); err == nil {
			t.Fatalf("file.mkdir(dir=%q) was accepted", bad)
		}
		if _, err := rpcCallMap(t, peer, rpcFileCopy, map[string]any{"paths": []string{bad}, "cwd": proj, "dir": "~/onlydest"}); err == nil {
			t.Fatalf("file.copy(path=%q) was accepted", bad)
		}
		if _, err := rpcCallMap(t, peer, rpcFileZip, map[string]any{"paths": []string{bad}, "cwd": proj}); err == nil {
			t.Fatalf("file.zip(path=%q) was accepted", bad)
		}
		if _, err := rpcCallMap(t, peer, rpcFsFind, map[string]any{"cwd": bad}); err == nil {
			t.Fatalf("fs.find(%q) was accepted", bad)
		}
		if bad != "" {
			if _, err := rpcCallMap(t, peer, rpcFsList, map[string]any{"path": bad, "cwd": proj}); err == nil {
				t.Fatalf("fs.list(path=%q, cwd=proj) was accepted instead of erroring", bad)
			}
			if _, err := rpcCallMap(t, peer, rpcFileZip, map[string]any{"paths": []string{"~/proj/onlyplain"}, "cwd": proj, "dir": bad}); err == nil {
				t.Fatalf("file.zip(dir=%q) was accepted instead of erroring", bad)
			}
		}
		var stRes struct {
			Stats []node.PathStat `json:"stats"`
		}
		if err := peer.Call(context.Background(), rpcFsStat, map[string]any{"paths": []string{bad}, "cwd": proj}, &stRes); err != nil {
			t.Fatalf("fs.stat(%q): %v", bad, err)
		}
		if len(stRes.Stats) != 1 || stRes.Stats[0].Kind != "missing" {
			t.Fatalf("fs.stat(%q) = %+v, want missing", bad, stRes.Stats)
		}
	}

	// Pathguard / authorization remains intact for trailing-space symlinks to protected secrets.
	secretDir := filepath.Join(home, ".ssh")
	makeFile(t, filepath.Join(secretDir, "id_ed25519"), "PRIVATE")
	if err := os.Symlink(filepath.Join(secretDir, "id_ed25519"), filepath.Join(proj, "link ")); err == nil {
		if _, err := rpcCallMap(t, peer, rpcFileRead, map[string]any{"path": "~/proj/link "}); err == nil {
			t.Fatal("file.read followed trailing-space symlink into ~/.ssh")
		}
	}
}
