package extmgr

// Files from the user (docs/extensions/extensions.md "Files from the user", #29546): a page whose ui contribution
// declares upload offers a button whose action asks for files (action.upload). The app creates an upload for each file
// (its name and size, held to the page's declaration), sends its bytes in chunks small enough for any relay, and then
// sends the action with the finished uploads. The manager moves each into the extension's own data directory, hands
// them to ui.action as files and deletes what is left there once the action returns. An upload nobody finishes or uses
// expires after uploadExpiry. The bytes never pass through one request, so a large file is never held in memory.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extension"
)

const (
	// uploadChunkMost is the most one chunk carries: well under the hub's relay limit, so a chunk is one request.
	uploadChunkMost = 8 << 20
	// uploadPendingMost and uploadPendingBytesMost bound one extension's unfinished and unused uploads (their
	// declared sizes); uploadAllBytesMost bounds every extension's together.
	uploadPendingMost      = 32
	uploadPendingBytesMost = 4 << 30
	uploadAllBytesMost     = 8 << 30
	// uploadExpiry is how long an upload waits to be finished and used.
	uploadExpiry = time.Hour
	// uploadDir is where uploads wait, inside each extension's data directory.
	uploadDir = ".persona-uploads"
)

// uploadError is a refused upload: the status and code the app is answered with.
type uploadError struct {
	status int
	code   string
	msg    string
}

func (e *uploadError) Error() string { return e.msg }

func uploadRefused(status int, code, format string, args ...any) error {
	return &uploadError{status: status, code: code, msg: fmt.Sprintf(format, args...)}
}

type uploadStarted struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	ChunkBytes int       `json:"chunk_bytes"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type uploadProgress struct {
	Received int64 `json:"received"`
}

// pendingUpload is one file on its way: whose page it is for, its name and size, how much has come.
type pendingUpload struct {
	id, extension, ui, name string
	size, received          int64
	dir                     string // the extension's upload directory
	created                 time.Time
	writing                 bool
}

func (u *pendingUpload) part() string { return filepath.Join(u.dir, u.id+".part") }

// uploads are the manager's pending uploads.
type uploads struct {
	mu  sync.Mutex
	m   map[string]*pendingUpload
	now func() time.Time
}

func (s *uploads) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// sweepLocked drops the uploads that expired, with their files.
func (s *uploads) sweepLocked() {
	cut := s.clock().Add(-uploadExpiry)
	for id, u := range s.m {
		if u.created.Before(cut) && !u.writing {
			_ = os.Remove(u.part())
			delete(s.m, id)
		}
	}
}

// pendingLocked are extension id's pending uploads and their declared bytes, and every extension's bytes.
func (s *uploads) pendingLocked(id string) (n int, bytes, all int64) {
	for _, u := range s.m {
		all += u.size
		if u.extension == id {
			n++
			bytes += u.size
		}
	}
	return n, bytes, all
}

// uploadName is the name a user's file keeps: its last path element, without control characters or leading dots,
// at most 255 bytes; "" when nothing is left.
func uploadName(raw string) string {
	raw = strings.ReplaceAll(raw, "\\", "/")
	raw = raw[strings.LastIndex(raw, "/")+1:]
	raw = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, raw)
	raw = strings.TrimLeft(strings.TrimSpace(raw), ".")
	if len(raw) <= 255 {
		return raw
	}
	// too long: the end of the name goes, its extension stays (when it is a short one)
	stem, ext := raw, filepath.Ext(raw)
	if len(ext) > 16 {
		ext = ""
	}
	stem = strings.TrimSuffix(stem, ext)
	for len(stem)+len(ext) > 255 {
		_, n := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-n]
	}
	return stem + ext
}

// uploadPage is extension id's enabled ui contribution uiID that takes files, with its declaration.
func (h *Manager) uploadPage(id, uiID string) (*extension.Extension, extension.UIItem, error) {
	p := h.extensions.reg.Get(id)
	hp := h.extensions.get(id)
	if p == nil || !p.Record.Enabled || hp == nil || hp.proc == nil {
		return nil, extension.UIItem{}, errNoExtension
	}
	i := slices.IndexFunc(p.Manifest.UIs(), func(u extension.UIItem) bool { return u.ID == uiID })
	if i < 0 || p.Manifest.UIs()[i].Upload == nil {
		return nil, extension.UIItem{}, uploadRefused(http.StatusNotFound, "not_found", "%s/%s takes no files", id, uiID)
	}
	return p, p.Manifest.UIs()[i], nil
}

// startUpload creates an upload of a file called name of size bytes for page uiID of extension id.
func (h *Manager) startUpload(id, uiID, name string, size int64) (*pendingUpload, error) {
	_, item, err := h.uploadPage(id, uiID)
	if err != nil {
		return nil, err
	}
	up := item.Upload
	name = uploadName(name)
	if name == "" {
		return nil, uploadRefused(http.StatusBadRequest, "bad_request", "the file has no name")
	}
	if ext := strings.ToLower(filepath.Ext(name)); !slices.Contains(up.Accept, ext) {
		return nil, uploadRefused(http.StatusUnsupportedMediaType, "upload_type", "%s takes only %s files", item.Title, strings.Join(up.Accept, ", "))
	}
	if size < 0 || size > int64(up.MaxBytes) {
		return nil, uploadRefused(http.StatusRequestEntityTooLarge, "upload_too_large", "%s takes files of at most %d bytes", item.Title, up.MaxBytes)
	}
	dir := filepath.Join(h.extensions.reg.DataDir(id), uploadDir)
	s := &h.uploads
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]*pendingUpload{}
	}
	s.sweepLocked()
	n, bytes, all := s.pendingLocked(id)
	if n >= uploadPendingMost || bytes+size > uploadPendingBytesMost || all+size > uploadAllBytesMost {
		return nil, uploadRefused(http.StatusTooManyRequests, "upload_quota", "too many files on their way; finish or wait for the others")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	cleanStaleUploads(dir, s.clock().Add(-uploadExpiry), s.m)
	var b [12]byte
	_, _ = rand.Read(b[:])
	u := &pendingUpload{id: "up_" + hex.EncodeToString(b[:]), extension: id, ui: uiID, name: name, size: size, dir: dir, created: s.clock()}
	f, err := os.OpenFile(u.part(), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	_ = f.Close()
	s.m[u.id] = u
	return u, nil
}

// cleanStaleUploads removes what an earlier run left in dir (a manager stopped mid-upload or mid-action): entries
// older than cut that no pending upload holds.
func cleanStaleUploads(dir string, cut time.Time, pending map[string]*pendingUpload) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		id := strings.TrimSuffix(e.Name(), ".part")
		if _, held := pending[id]; held {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().Before(cut) {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}

// putChunk writes the bytes of body at offset of upload uid of extension id: offset must be what has come so far,
// and the chunk at most uploadChunkMost and no more than the file has left. It answers what has come since.
func (h *Manager) putChunk(id, uid string, offset int64, body io.Reader) (int64, error) {
	s := &h.uploads
	s.mu.Lock()
	u := s.m[uid]
	switch {
	case u == nil || u.extension != id:
		s.mu.Unlock()
		return 0, uploadRefused(http.StatusNotFound, "not_found", "no such upload")
	case u.writing:
		s.mu.Unlock()
		return u.received, uploadRefused(http.StatusConflict, "upload_busy", "a chunk of this upload is on its way")
	case offset != u.received:
		s.mu.Unlock()
		return u.received, uploadRefused(http.StatusConflict, "upload_offset", "the upload has %d bytes; send from there", u.received)
	}
	u.writing = true
	left := min(u.size-u.received, uploadChunkMost)
	s.mu.Unlock()
	n, err := writeChunk(u.part(), offset, body, left)
	s.mu.Lock()
	defer s.mu.Unlock()
	u.writing = false
	if err != nil {
		return u.received, err
	}
	u.received += n
	return u.received, nil
}

// writeChunk appends at most left bytes of body to file at offset; more than left is refused, the file kept as it was.
func writeChunk(file string, offset int64, body io.Reader, left int64) (int64, error) {
	f, err := os.OpenFile(file, os.O_WRONLY, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return 0, err
	}
	n, err := io.Copy(f, io.LimitReader(body, left+1))
	if err == nil && n > left {
		err = uploadRefused(http.StatusRequestEntityTooLarge, "upload_too_large", "the chunk is larger than the file has left (%d bytes)", left)
	}
	if err != nil {
		_ = f.Truncate(offset)
		return 0, err
	}
	return n, nil
}

// cancelUpload drops upload uid of extension id with what has come of it.
func (h *Manager) cancelUpload(id, uid string) bool {
	s := &h.uploads
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.m[uid]
	if u == nil || u.extension != id || u.writing {
		return false
	}
	_ = os.Remove(u.part())
	delete(s.m, uid)
	return true
}

// claimUploads takes the finished uploads ids for an action of page item of extension id: each is moved to a
// directory of its own in the extension's data directory under its name, and given as a file. done deletes those
// directories (the extension moved or copied what it keeps). Nothing is taken when one of them cannot be.
func (h *Manager) claimUploads(id string, item extension.UIItem, ids []string) (files []wire.UIFile, done func(), err error) {
	up := item.Upload
	switch {
	case up == nil:
		return nil, nil, uploadRefused(http.StatusBadRequest, "bad_request", "%s takes no files", item.Title)
	case len(ids) > extension.UploadFiles(up):
		return nil, nil, uploadRefused(http.StatusBadRequest, "upload_count", "%s takes at most %d files at once", item.Title, extension.UploadFiles(up))
	}
	s := &h.uploads
	s.mu.Lock()
	var taken []*pendingUpload
	for i, uid := range ids {
		u := s.m[uid]
		if u == nil || u.extension != id || u.ui != item.ID || slices.Contains(ids[:i], uid) {
			s.mu.Unlock()
			return nil, nil, uploadRefused(http.StatusNotFound, "not_found", "no such upload")
		}
		if u.writing || u.received != u.size {
			s.mu.Unlock()
			return nil, nil, uploadRefused(http.StatusConflict, "upload_unfinished", "%s has not finished uploading", u.name)
		}
		taken = append(taken, u)
	}
	for _, u := range taken {
		delete(s.m, u.id)
	}
	s.mu.Unlock()
	var dirs []string
	done = func() {
		for _, d := range dirs {
			_ = os.RemoveAll(d)
		}
	}
	for _, u := range taken {
		d := filepath.Join(u.dir, u.id)
		if err = os.Mkdir(d, 0o700); err == nil {
			err = os.Rename(u.part(), filepath.Join(d, u.name))
		}
		dirs = append(dirs, d)
		if err != nil {
			for _, rest := range taken {
				_ = os.Remove(rest.part())
			}
			done()
			return nil, nil, err
		}
		files = append(files, wire.UIFile{Name: u.name, Size: int(u.size), Path: filepath.Join(d, u.name)})
	}
	return files, done, nil
}

// writeUploadError answers a refused upload with its status and code, anything else as the extension routes do.
func writeUploadError(w http.ResponseWriter, r *http.Request, err error) bool {
	var ue *uploadError
	switch {
	case errors.As(err, &ue):
		writeExtensionResponseError(w, r, ue.status, ue.code, ue)
	case errors.Is(err, errNoExtension):
		writeExtensionResponseError(w, r, http.StatusNotFound, "not_found", err)
	default:
		return false
	}
	return true
}

// extensionUploadRoutes are the upload paths (docs/extensions/extensions.md "Files from the user"), for a device
// with full access only:
//
//	POST   /api/v1/extensions/{id}/-/ui/{ui}/uploads  {name, size} → {id, chunk_bytes, expires_at}
//	PUT    /api/v1/extensions/{id}/-/uploads/{upload}?offset=N   the chunk's bytes → {received, size}
//	DELETE /api/v1/extensions/{id}/-/uploads/{upload}
func (h *Manager) extensionUploadRoutes(api *http.ServeMux) {
	full := func(w http.ResponseWriter, r *http.Request) bool {
		if principalOf(r.Context()).Role != roleFull {
			writeExtensionResponseError(w, r, http.StatusForbidden, "forbidden", errors.New("a device with full access uploads files"))
			return false
		}
		return true
	}
	api.HandleFunc("POST /api/v1/extensions/{id}/-/ui/{ui}/uploads", func(w http.ResponseWriter, r *http.Request) {
		if !full(w, r) {
			return
		}
		var in struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
		}
		if !readExtensionJSON(w, r, &in) {
			return
		}
		u, err := h.startUpload(r.PathValue("id"), r.PathValue("ui"), in.Name, in.Size)
		if err != nil {
			if !writeUploadError(w, r, err) {
				writeExtensionResponseError(w, r, http.StatusInternalServerError, "internal", err)
			}
			return
		}
		writeJSON(w, uploadStarted{ID: u.id, Name: u.name, ChunkBytes: uploadChunkMost, ExpiresAt: u.created.Add(uploadExpiry).UTC()})
	})
	api.HandleFunc("PUT /api/v1/extensions/{id}/-/uploads/{upload}", func(w http.ResponseWriter, r *http.Request) {
		if !full(w, r) {
			return
		}
		offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
		if err != nil || offset < 0 {
			writeExtensionResponseError(w, r, http.StatusBadRequest, "bad_request", errors.New("offset is the byte the chunk starts at"))
			return
		}
		received, err := h.putChunk(r.PathValue("id"), r.PathValue("upload"), offset, r.Body)
		if err != nil {
			var ue *uploadError
			if errors.As(err, &ue) && ue.status == http.StatusConflict {
				w.Header().Set("Upload-Offset", strconv.FormatInt(received, 10))
			}
			if !writeUploadError(w, r, err) {
				writeExtensionResponseError(w, r, http.StatusInternalServerError, "internal", err)
			}
			return
		}
		writeJSON(w, uploadProgress{Received: received})
	})
	api.HandleFunc("DELETE /api/v1/extensions/{id}/-/uploads/{upload}", func(w http.ResponseWriter, r *http.Request) {
		if !full(w, r) {
			return
		}
		if !h.cancelUpload(r.PathValue("id"), r.PathValue("upload")) {
			writeExtensionResponseError(w, r, http.StatusNotFound, "not_found", errors.New("no such upload"))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
