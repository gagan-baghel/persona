package mail

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	gomessage "github.com/emersion/go-message"
	gomail "github.com/emersion/go-message/mail"
)

// attachmentMetadata binds IDs to MIME order, metadata and decoded content.
func attachmentMetadata(h *gomail.AttachmentHeader, body io.Reader, index int, dst io.Writer) (Attachment, error) {
	name, ct := PartName(h), PartType(h)
	sum := sha256.New()
	fmt.Fprintf(sum, "%d\x00%s\x00%s\x00", index, name, ct)
	n, err := io.Copy(io.MultiWriter(sum, dst), body)
	return Attachment{ID: MailAttachmentID(strconv.Itoa(index) + "-" + hex.EncodeToString(sum.Sum(nil))), Filename: name, Mime: ct, Size: n}, err
}

// nextAttachment is the shared flat walk for listings and downloads. Count
// a physical file before decoding its body, even if that decode later fails.
// Unknown charsets retain their raw bytes. Unknown transfer encodings have
// no usable header and are skipped by both callers.
func nextAttachment(r *gomail.Reader) (*gomail.AttachmentHeader, io.Reader, error) {
	for {
		part, err := r.NextPart()
		if gomessage.IsUnknownEncoding(err) {
			continue
		}
		if err != nil && !gomessage.IsUnknownCharset(err) {
			return nil, nil, err
		}
		switch h := part.Header.(type) {
		case *gomail.InlineHeader:
			// Apple Mail marks named files inline. Broken disposition
			// parameters can also make an attached text file look inline.
			if isFilePart(h.Header) {
				return &gomail.AttachmentHeader{Header: h.Header}, part.Body, nil
			}
		case *gomail.AttachmentHeader:
			disp := headerToken(h.Get("Content-Disposition"))
			if (disp == "inline" && !isFilePart(h.Header)) || (disp != "attachment" && strings.HasPrefix(contentMediaType(h.Header), "text/")) {
				continue
			}
			return h, part.Body, nil
		}
	}
}

// isFilePart: the part is marked attachment, or it is marked inline, named, and neither text nor an image.
func isFilePart(h gomessage.Header) bool {
	disposition, contentType := h.Get("Content-Disposition"), h.Get("Content-Type")
	switch headerToken(disposition) {
	case "attachment":
		return true
	case "inline":
		return !staysInline(headerToken(contentType)) && (hasParam(disposition, "filename") || hasParam(contentType, "name"))
	}
	return false
}

// staysInline: inline parts of these media types are body, never attachments. No type means text/plain (RFC 2045).
func staysInline(mediaType string) bool {
	return mediaType == "" || strings.HasPrefix(mediaType, "text/") || strings.HasPrefix(mediaType, "image/") ||
		strings.HasPrefix(mediaType, "multipart/")
}

// headerToken is a raw header value's leading token (the media type or disposition), lowercased, even when the
// parameters after it do not parse.
func headerToken(value string) string {
	token, _, _ := strings.Cut(value, ";")
	return strings.ToLower(strings.TrimSpace(token))
}

// contentMediaType is h's lowercased media type, falling back to headerToken when a parameter fails to parse.
func contentMediaType(h gomessage.Header) string {
	if mt, _, err := h.ContentType(); err == nil {
		return mt
	}
	return headerToken(h.Get("Content-Type"))
}

// hasParam reports whether a raw header value carries a non-empty key parameter in any form (key=, or the RFC 2231
// key*= and key*0=), including values in a syntax or charset Go's mime package rejects.
func hasParam(value, key string) bool {
	params, _ := MediaParams(value)
	return params[key] != ""
}

// cappedSpool stores at most left bytes but consumes the full stream. Hashing and MIME parsing therefore see
// all the data, so identity checks and the IMAP connection remain correct even when the saved file is too large.
type cappedSpool struct {
	file io.Writer
	left int64
}

func (w *cappedSpool) Write(p []byte) (int, error) {
	keep := min(int64(len(p)), w.left)
	if keep > 0 {
		n, err := w.file.Write(p[:int(keep)])
		w.left -= int64(n)
		if err != nil {
			return n, err
		}
		if n != int(keep) {
			return n, io.ErrShortWrite
		}
	}
	return len(p), nil
}

func messageAttachments(raw []byte) []Attachment {
	var out []Attachment
	r, _ := gomail.CreateReader(bytes.NewReader(raw))
	if r == nil {
		return nil
	}
	defer r.Close()
	for index := 1; ; index++ {
		h, body, err := nextAttachment(r)
		if err != nil {
			return out
		}
		a, err := attachmentMetadata(h, body, index, io.Discard)
		if err == nil {
			out = append(out, a)
		}
	}
}

// MaxAttachmentBytes is the hard limit on decoded bytes for both downloads
// and saves. A caller may impose a smaller limit.
const MaxAttachmentBytes = 25 << 20

var (
	ErrAttachmentTooLarge = errors.New("attachment too large")
	errAttachmentNotFound = errors.New("attachment not found")
)

func attachmentIndex(id string) (int, error) {
	indexText, digest, ok := strings.Cut(id, "-")
	index, parseErr := strconv.Atoi(indexText)
	if !ok || parseErr != nil || index < 1 || len(digest) != 64 {
		return 0, errors.New("invalid attachment id")
	}
	return index, nil
}

// ReadAttachment gives read a verified, seekable attachment for the duration
// of the call. The historical digest identifies a part, never an account.
// Resolve and authorize the requested mailbox before using that digest.
func (s *IMAP) ReadAttachment(ctx context.Context, accountID string, uid uint32, mailbox, id string, limit int64, read func(Attachment, io.ReadSeeker) error) (Attachment, error) {
	if uid == 0 {
		return Attachment{}, errors.New("invalid uid")
	}
	a, err := s.host.Account(accountID)
	if err != nil {
		return Attachment{}, err
	}
	if accountID == "" || a.ID.String() != accountID {
		return Attachment{}, errAttachmentNotFound
	}
	index, err := attachmentIndex(id)
	if err != nil {
		return Attachment{}, err
	}
	if mailbox == "" {
		mailbox = "INBOX"
	}
	grant, err := s.host.Grant(a)
	if err != nil {
		return Attachment{}, err
	}
	limit = min(limit, MaxAttachmentBytes)
	file, err := os.CreateTemp("", "persona-mail-attachment-*")
	if err != nil {
		return Attachment{}, err
	}
	defer os.Remove(file.Name())
	defer file.Close()

	var meta Attachment
	err = s.withConn(ctx, a, "attachment "+mailbox, func(c *imapclient.Client) error {
		// A reconnect starts a new stream, including a fresh byte budget.
		if err := file.Truncate(0); err != nil {
			return err
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if _, err := c.Select(mailbox, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
			return err
		}
		dst := &cappedSpool{file: file, left: limit}
		part, err := fetchPart(c, imap.UID(uid), index, dst)
		if err != nil {
			return err
		}
		if part.ID.String() != id {
			return errAttachmentNotFound
		}
		meta = part
		return nil
	})
	if err != nil {
		return Attachment{}, err
	}
	if err := grant.Check(); err != nil {
		return Attachment{}, err
	}
	if meta.Size > limit {
		return meta, fmt.Errorf("%w: %d bytes, the limit is %d", ErrAttachmentTooLarge, meta.Size, limit)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return Attachment{}, err
	}
	return meta, read(meta, file)
}

// fetchPart requests only BODY.PEEK, available on IMAP4rev1. A UID can
// follow the literal, so check it before releasing any of the spooled data.
func fetchPart(c *imapclient.Client, uid imap.UID, index int, dst io.Writer) (Attachment, error) {
	fetch := c.Fetch(imap.UIDSetNum(uid), &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{{Peek: true}}})
	defer fetch.Close()
	var meta Attachment
	for message := fetch.Next(); message != nil; message = fetch.Next() {
		var got imap.UID
		for item := message.Next(); item != nil; item = message.Next() {
			switch item := item.(type) {
			case imapclient.FetchItemDataUID:
				got = item.UID
			case imapclient.FetchItemDataBodySection:
				if item.Literal == nil || meta.ID != "" {
					return Attachment{}, errAttachmentNotFound
				}
				part, err := spoolPart(item.Literal, index, dst)
				if err != nil {
					return Attachment{}, err
				}
				meta = part
			}
		}
		if got != uid {
			return Attachment{}, errAttachmentNotFound
		}
	}
	if err := fetch.Close(); err != nil {
		return Attachment{}, err
	}
	if meta.ID == "" {
		return Attachment{}, errAttachmentNotFound
	}
	return meta, nil
}

func spoolPart(raw io.Reader, index int, dst io.Writer) (Attachment, error) {
	reader, err := gomail.CreateReader(raw)
	if reader == nil {
		return Attachment{}, err
	}
	defer reader.Close()
	for ordinal := 1; ; ordinal++ {
		header, body, err := nextAttachment(reader)
		if err == io.EOF {
			return Attachment{}, errAttachmentNotFound
		}
		if err != nil {
			return Attachment{}, err
		}
		if ordinal == index {
			return attachmentMetadata(header, body, ordinal, dst)
		}
	}
}

// FetchAttachment is the bounded in-memory form for mail_save_attachment.
func (s *IMAP) FetchAttachment(ctx context.Context, accountID string, uid uint32, mailbox, id string, limit int64) (Attachment, []byte, error) {
	var data []byte
	meta, err := s.ReadAttachment(ctx, accountID, uid, mailbox, id, limit, func(a Attachment, r io.ReadSeeker) error {
		b, err := io.ReadAll(io.LimitReader(r, a.Size+1))
		if err != nil {
			return err
		}
		if int64(len(b)) != a.Size {
			return errors.New("attachment changed while reading")
		}
		data = b
		return nil
	})
	return meta, data, err
}
