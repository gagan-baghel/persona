package program

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	portable "github.com/nwverse/persona/server/extensions/mail"
)

var ErrAttachmentTooLarge = portable.ErrAttachmentTooLarge

func (s *Service) FetchAttachment(ctx context.Context, accountID string, uid uint32, mailbox, id string, max int64) (Attachment, []byte, error) {
	meta, data, err := s.imap().FetchAttachment(ctx, accountID, uid, mailbox, id, max)
	return meta, data, hostError(err)
}

func (s *Service) handleAttachment(w http.ResponseWriter, r *http.Request) {
	uid, err := strconv.ParseUint(r.PathValue("uid"), 10, 32)
	if err != nil || uid == 0 {
		writeError(w, http.StatusBadRequest, errors.New("invalid uid"))
		return
	}
	serve := func(metadata Attachment, file io.ReadSeeker) error {
		ct := metadata.Mime
		if ct == "" {
			ct = "application/octet-stream"
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": metadata.Filename}))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("ETag", `"`+metadata.ID.String()+`"`)
		// ServeContent handles Range, If-Range, Content-Range and 416 over decoded bytes.
		http.ServeContent(w, r, metadata.Filename, time.Time{}, file)
		return nil
	}
	_, err = s.imap().ReadAttachment(r.Context(), r.PathValue("aid"), uint32(uid), r.URL.Query().Get("mailbox"), r.PathValue("attachment"), MaxSavedAttachment, serve)
	if errors.Is(err, ErrAttachmentTooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, err)
	} else if err != nil {
		s.fail(w, hostError(err))
	}
}
