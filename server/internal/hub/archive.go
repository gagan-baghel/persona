package hub

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

const archiveCallTimeout = time.Minute

func (h *Hub) archiveCallErr(w http.ResponseWriter, r *http.Request, err error) {
	if h.nodeOutdated(w, r, err, "hub-download.outdated_archive", nil) {
		return
	}
	var re *rpc.Error
	if errors.As(err, &re) {
		lw := routeLanguageWriter{ResponseWriter: w, language: h.requestLang(r)}
		switch re.Code {
		case proto.CodeArchiveUnsupported:
			writeErrCode(lw, http.StatusUnsupportedMediaType, re.Code, i18n.Err("hub-download.archive_unsupported", nil))
			return
		case proto.CodeArchiveEncrypted:
			writeErrCode(lw, http.StatusUnprocessableEntity, re.Code, i18n.Err("hub-download.archive_encrypted", nil))
			return
		case proto.CodeArchiveCorrupt:
			writeErrCode(lw, http.StatusUnprocessableEntity, re.Code, i18n.Err("hub-download.archive_corrupt", nil))
			return
		case proto.CodeArchiveTooLarge:
			writeErrCode(lw, http.StatusRequestEntityTooLarge, re.Code, i18n.Err("hub-download.archive_too_large", nil))
			return
		case proto.CodeArchiveSymlink:
			writeErrCode(lw, http.StatusUnprocessableEntity, re.Code, i18n.Err("hub-download.archive_symlink", nil))
			return
		case proto.CodeArchiveInvalidEntry:
			writeErrCode(lw, http.StatusBadRequest, re.Code, i18n.Err("hub-download.archive_invalid_entry", nil))
			return
		}
	}
	callErr(w, r, err)
}

// archiveList relays GET /api/v1/machines/{mid}/file/archive to the node's file.archive_list RPC.
func (h *Hub) archiveList(w http.ResponseWriter, r *http.Request, m *Machine) {
	q := r.URL.Query()
	req := proto.ArchiveListRequest{
		Path: q.Get("path"),
		Cwd:  q.Get("cwd"),
	}
	if strings.TrimSpace(req.Path) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("path is required"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), archiveCallTimeout)
	defer cancel()
	var out proto.ArchiveListResponse
	if err := m.call(ctx, proto.MethodFileArchiveList, req, &out); err != nil {
		h.archiveCallErr(w, r, err)
		return
	}
	if out.Entries == nil {
		out.Entries = []proto.ArchiveEntry{}
	}
	writeJSON(w, out)
}

// archiveEntry streams GET /api/v1/machines/{mid}/file/archive/entry from the node's file.archive_entry RPC.
func (h *Hub) archiveEntry(w http.ResponseWriter, r *http.Request, m *Machine) {
	q := r.URL.Query()
	req := proto.ArchiveEntryRequest{
		Path:     q.Get("path"),
		Cwd:      q.Get("cwd"),
		Entry:    q.Get("entry"),
		Revision: q.Get("revision"),
		Offset:   0,
		Length:   proto.ArchiveEntryChunkBytes,
	}
	if strings.TrimSpace(req.Path) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("path is required"))
		return
	}
	if strings.TrimSpace(req.Entry) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("entry is required"))
		return
	}

	fetch := func(p proto.ArchiveEntryRequest) (*proto.ArchiveEntryChunk, error) {
		ctx, cancel := context.WithTimeout(r.Context(), archiveCallTimeout)
		defer cancel()
		var out proto.ArchiveEntryChunk
		if err := m.call(ctx, proto.MethodFileArchiveEntry, p, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}

	first, err := fetch(req)
	if err != nil {
		h.archiveCallErr(w, r, err)
		return
	}
	if first.Revision == "" || first.Offset != 0 || int64(len(first.Data)) > proto.ArchiveMaxEntryBytes {
		writeErr(w, http.StatusBadGateway, errors.New("invalid archive entry metadata"))
		return
	}

	contentType, mediaType := downloadMIME(first.Mime)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("ETag", fmt.Sprintf("%q", archiveEntryETag(first.Revision, first.Entry)))
	disposition := "attachment"
	if q.Get("inline") == "1" && inlineMime(mediaType) {
		disposition = "inline"
	}
	name := first.Name
	if name == "" {
		name = "entry"
	}
	w.Header().Set("Content-Disposition", contentDisposition(disposition, name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if contentType != "application/pdf" {
		w.Header().Set("Content-Security-Policy", "sandbox")
	}
	if !first.Modified.IsZero() {
		w.Header().Set("Last-Modified", first.Modified.UTC().Format(http.TimeFormat))
	}
	if first.EOF {
		w.Header().Set("Content-Length", strconv.Itoa(len(first.Data)))
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}

	rc := http.NewResponseController(w)
	if len(first.Data) > 0 {
		if _, err := w.Write(first.Data); err != nil {
			return
		}
		_ = rc.Flush()
	}
	if first.EOF {
		return
	}

	written := int64(len(first.Data))
	streamID := first.StreamID
	pathResolved := first.Path
	if pathResolved == "" {
		pathResolved = req.Path
	}

	for {
		nextReq := proto.ArchiveEntryRequest{
			Path:     pathResolved,
			Cwd:      req.Cwd,
			Entry:    req.Entry,
			Revision: first.Revision,
			StreamID: streamID,
			Offset:   written,
			Length:   proto.ArchiveEntryChunkBytes,
		}
		chunk, err := fetch(nextReq)
		if err != nil {
			if r.Context().Err() == nil {
				h.logf("[%s] archive entry stream from %s aborted at byte %d: %v", w.Header().Get("X-Request-Id"), m.cfg.ID, written, err)
			}
			panic(http.ErrAbortHandler)
		}
		if chunk.Offset != written || chunk.Revision != first.Revision ||
			written+int64(len(chunk.Data)) > proto.ArchiveMaxEntryBytes ||
			(!chunk.EOF && len(chunk.Data) == 0) {
			if r.Context().Err() == nil {
				h.logf("[%s] archive entry stream from %s failed consistency check at byte %d", w.Header().Get("X-Request-Id"), m.cfg.ID, written)
			}
			panic(http.ErrAbortHandler)
		}
		if len(chunk.Data) > 0 {
			if _, err := w.Write(chunk.Data); err != nil {
				return
			}
			_ = rc.Flush()
			written += int64(len(chunk.Data))
		}
		streamID = chunk.StreamID
		if chunk.EOF {
			return
		}
	}
}

func archiveEntryETag(revision, entry string) string {
	sum := sha256.Sum256([]byte(revision + "\x00" + entry))
	return revision + "-" + hex.EncodeToString(sum[:8])
}
