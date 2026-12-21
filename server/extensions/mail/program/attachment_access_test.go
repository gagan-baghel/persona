package program

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func checkSpoolEmpty(t *testing.T, dir string) {
	t.Helper()
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatalf("spool has %d files, read error %v", len(files), err)
	}
}

func TestAttachmentAccountScopeAndLegacyReference(t *testing.T) {
	first, second := newTestIMAP(t), newTestIMAP(t)
	s := newServiceWithAccount(t, first)
	other := second.testAccount()
	other.ID = "acc_other"
	registerTestAccount(s, other)
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	raw := namedAttachmentMessage("Content-Type: application/pdf\r\nContent-Disposition: attachment; filename=test.pdf\r\n")
	uid := uint32(first.appendMessage(t, "INBOX", raw))
	if uint32(second.appendMessage(t, "INBOX", strings.Replace(raw, "YWJj", "ZGVm", 1))) != uid {
		t.Fatal("fixture needs overlapping UIDs")
	}
	// Saved before the migration, without a fresh listing or lookup table.
	const id = "1-3bd1aca0ade7ef3d43d756d7297b1c7e47490af7a19959ac72b4cd74b4689d4d"
	ctx := t.Context()
	meta, data, err := s.FetchAttachment(ctx, "acc_test", uid, "", id, 3)
	if err != nil || meta.ID.String() != id || string(data) != "abc" {
		t.Fatalf("legacy reference failed: %v", err)
	}
	for _, account := range []string{"acc_other", "missing"} {
		if _, data, err := s.FetchAttachment(ctx, account, uid, "", id, MaxSavedAttachment); err == nil || data != nil {
			t.Fatal("attachment crossed accounts")
		}
		res := httptest.NewRecorder()
		path := "/api/v1/mail/messages/" + account + "/" + itoa(uid) + "/attachments/" + id
		s.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		if res.Code != http.StatusNotFound || strings.Contains(res.Body.String(), "abc") {
			t.Fatalf("foreign attachment response %d", res.Code)
		}
		checkSpoolEmpty(t, dir)
	}
	abort := errors.New("download interrupted")
	_, err = s.imap().ReadAttachment(ctx, "acc_test", uid, "", id, 3, func(_ Attachment, r io.ReadSeeker) error {
		f := r.(*os.File)
		if stat, err := f.Stat(); err != nil || stat.Size() != 3 || stat.Mode().Perm()&0077 != 0 {
			t.Fatal("unexpected size or permissions on live spool")
		}
		return abort
	})
	if !errors.Is(err, abort) {
		t.Fatalf("read callback: %v", err)
	}
	checkSpoolEmpty(t, dir)
	if err := s.DeleteAccount("acc_test"); err != nil {
		t.Fatal(err)
	}
	if _, data, err := s.FetchAttachment(ctx, "acc_test", uid, "", id, 3); err == nil || data != nil {
		t.Fatal("deleted account still served attachment")
	}
	checkSpoolEmpty(t, dir)
}

func TestAttachmentHardLimitAndCleanup(t *testing.T) {
	srv := newTestIMAP(t)
	s := newServiceWithAccount(t, srv)
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	body := strings.Repeat("x", MaxSavedAttachment+1)
	raw := "From: me@example.com\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=test.pdf\r\n\r\n" + body
	uid := uint32(srv.appendMessage(t, "INBOX", raw))
	var msg MailMessage
	parseMessage([]byte(raw), &msg)
	if len(msg.Attachments) != 1 {
		t.Fatal("expected one attachment")
	}
	id := msg.Attachments[0].ID.String()
	if _, data, err := s.FetchAttachment(t.Context(), "acc_test", uid, "", id, MaxSavedAttachment+1); !errors.Is(err, ErrAttachmentTooLarge) || data != nil {
		t.Errorf("larger caller limit returned %d bytes, %v", len(data), err)
	}
	checkSpoolEmpty(t, dir)
	path := "/api/v1/mail/messages/acc_test/" + itoa(uid) + "/attachments/" + id
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Range", "bytes=0-1")
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusRequestEntityTooLarge || res.Header().Get("Content-Range") != "" {
		t.Errorf("oversized range response %d", res.Code)
	}
	checkSpoolEmpty(t, dir)
}
