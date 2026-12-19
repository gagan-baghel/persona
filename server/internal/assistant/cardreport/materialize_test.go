package cardreport

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
)

type memStore struct{ reports map[string]db.TodoReport }

func (m *memStore) PutTodoReport(_ context.Context, r db.TodoReport) error {
	if m.reports == nil {
		m.reports = map[string]db.TodoReport{}
	}
	m.reports[r.TodoID+"\x00"+r.ID] = r
	return nil
}
func (m *memStore) TodoReportContent(_ context.Context, todoID, id string) (db.TodoReport, error) {
	r, ok := m.reports[todoID+"\x00"+id]
	if !ok {
		return db.TodoReport{}, db.ErrTodoImageNotFound
	}
	return r, nil
}

func TestMaterializeLocalReport(t *testing.T) {
	root := t.TempDir()
	body := "# Audit\n\nFull body **here**.\n"
	path := filepath.Join(root, "audit.md")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	st := &memStore{}
	links := []Link{{Label: "Full audit", URL: "file://" + path, Kind: "report"}}
	err := Materialize(context.Background(), st, "https://hub.example.com", []string{root}, "todo1", &links, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || !strings.HasPrefix(links[0].URL, "https://hub.example.com/report/todo1/rpt_") {
		t.Fatalf("links = %+v", links)
	}
	if strings.Contains(links[0].URL, root) {
		t.Fatal("local path leaked into URL")
	}
	id := strings.TrimPrefix(links[0].URL, "https://hub.example.com/report/todo1/")
	rep, err := st.TodoReportContent(context.Background(), "todo1", id)
	if err != nil {
		t.Fatal(err)
	}
	if string(rep.Data) != body || rep.Mime != "text/markdown; charset=utf-8" {
		t.Fatalf("bad stored report mime=%s data=%q", rep.Mime, rep.Data)
	}
}

func TestMaterializeDeduplicatesSameFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := &memStore{}
	links := []Link{{URL: path}, {URL: path}}
	if err := Materialize(context.Background(), st, "http://h", []string{root}, "t", &links, nil); err != nil {
		t.Fatal(err)
	}
	if links[0].URL != links[1].URL {
		t.Fatalf("duplicate file got two URLs: %q %q", links[0].URL, links[1].URL)
	}
	if len(st.reports) != 1 {
		t.Fatalf("stored %d reports, want 1", len(st.reports))
	}
}

func TestMaterializeRejectsOutOfRoot(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "x.md")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	links := []Link{{URL: outside}}
	err := Materialize(context.Background(), &memStore{}, "http://h", []string{root}, "t", &links, nil)
	if err == nil || !strings.Contains(err.Error(), "report link rejected") {
		t.Fatalf("err=%v want rejection", err)
	}
}

func TestMaterializeRequiresStoreAndBase(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a.md")
	_ = os.WriteFile(path, []byte("x"), 0o600)
	links := []Link{{URL: path}}
	if err := Materialize(context.Background(), nil, "http://h", []string{root}, "t", &links, nil); err == nil {
		t.Fatal("nil store accepted")
	}
	links = []Link{{URL: path}}
	if err := Materialize(context.Background(), &memStore{}, "", []string{root}, "t", &links, nil); err == nil {
		t.Fatal("empty base accepted")
	}
}

func TestStrictAndHTTPOnly(t *testing.T) {
	if _, err := Strict([]Link{{URL: "javascript:alert(1)"}}); err == nil {
		t.Fatal("javascript accepted by Strict")
	}
	if _, err := Strict([]Link{{URL: "/etc/passwd"}}); err == nil {
		t.Fatal("non-report path accepted by Strict")
	}
	got, err := Strict([]Link{{Label: "L", URL: "https://example.com/a"}})
	if err != nil || len(got) != 1 {
		t.Fatalf("valid http link: %+v err=%v", got, err)
	}
	if _, err := HTTPOnly("", []Link{{URL: "/tmp/a.md"}}); err == nil {
		t.Fatal("local link accepted by HTTPOnly")
	}
}
