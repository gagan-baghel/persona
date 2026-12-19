package localext

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
	"gopkg.in/yaml.v3"
)

func TestMemoryCardRoundTrip(t *testing.T) {
	dir := t.TempDir()
	name := "travel.md"
	path := filepath.Join(dir, name)
	indexPath := filepath.Join(dir, memoryIndexName)
	raw := "\ufeff---\r\n# Keep this comment\r\nname: travel\r\ndescription: >-\r\n  Seat preferences\r\n  for flights\r\nmetadata:\r\n  type: user\r\n  flags: &flags [true, 5, '2026-01-01']\r\nrelated: *flags\r\ncustom: {kept: yes}\r\n---\r\n\r\nWindow seat.\r\n"
	index := "# Recall\r\n- [Flight seats](./travel.md) — A reminder\r\n- [Other](other.md) — Keep this exactly.\r\n"
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	write(path, raw)
	write(indexPath, index)
	files := MemoryCards([]MemoryFile{{Name: memoryIndexName, Content: index}, {Name: name, Content: raw, regular: true}})
	if len(files) != 1 || files[0].Content != "" {
		t.Fatalf("structured response included storage text: %+v", files)
	}
	card := files[0].Card
	if card.Title != "Flight seats" || card.Category != "user" || card.Body != "Window seat." || card.Description != "Seat preferences for flights" || !card.EditMetadata {
		t.Fatalf("unexpected card: %+v", card)
	}

	body := "Aisle seat.\nFront row."
	result, err := EditMemoryCard(dir, name, assistantwire.MemoryEdit{Revision: card.Revision, Body: &body})
	if err != nil {
		t.Fatal(err)
	}
	rawBodyEdit := read(path)
	if rawBodyEdit != strings.Replace(raw, "Window seat.", "Aisle seat.\r\nFront row.", 1) || read(indexPath) != index {
		t.Fatalf("body-only edit changed metadata or line endings: %q", rawBodyEdit)
	}

	title, category := "Seats [outbound](window)", "project"
	result, err = EditMemoryCard(dir, name, assistantwire.MemoryEdit{
		Revision: result.(MemoryFile).Card.Revision, Title: &title, Category: &category,
	})
	if err != nil {
		t.Fatal(err)
	}
	updated := result.(MemoryFile).Card
	if updated.Title != title || updated.Category != category || updated.Body != body || updated.Revision == card.Revision {
		t.Fatalf("unexpected saved card: %+v", updated)
	}
	wantIndex := strings.Replace(index, "Flight seats", `Seats \[outbound\](window)`, 1)
	if got := read(indexPath); got != wantIndex {
		t.Fatalf("index = %q, want %q", got, wantIndex)
	}
	if line, ok := memoryIndexLineOf(wantIndex, name); !ok || !strings.Contains(line, " — A reminder") {
		t.Fatalf("could not find the renamed index link: %q", line)
	}
	oldNote, newNote := readMemoryCardNote(rawBodyEdit), readMemoryCardNote(read(path))
	if !strings.Contains(newNote.header, "# Keep this comment") || newNote.body != oldNote.body {
		t.Fatalf("editing metadata changed the comment or body: header %q, body %q", newNote.header, newNote.body)
	}
	decode := func(note memoryCardNote) map[string]any {
		t.Helper()
		var fields map[string]any
		if err := yaml.Unmarshal([]byte(note.header), &fields); err != nil {
			t.Fatal(err)
		}
		delete(fields, "name")
		delete(fields["metadata"].(map[string]any), "type")
		return fields
	}
	if before, after := decode(oldNote), decode(newNote); !reflect.DeepEqual(before, after) {
		t.Fatalf("unrecognized metadata changed: before %#v, after %#v", before, after)
	}

	write(path, read(path)+"Changed elsewhere.\r\n")
	if _, err = EditMemoryCard(dir, name, assistantwire.MemoryEdit{Revision: updated.Revision, Body: &body}); !memoryCardCode(err, assistantwire.MemoryEditConflict) {
		t.Fatalf("stale edit error = %v", err)
	}
	if !strings.HasSuffix(read(path), "Changed elsewhere.\r\n") || read(indexPath) != wantIndex {
		t.Fatal("a stale edit overwrote the newer memory")
	}
}

func TestMemoryCardKeepsLegacyAndUneditableMetadata(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		edit     string
		want     string
		editMeta bool
	}{
		{"plain", "Remember this.", "---\na heading\n---\nPlain text.", "---\n---\n---\na heading\n---\nPlain text.", true},
		{"malformed", "---\nmetadata: [broken\n---\n\nOriginal.", "Revised.", "---\nmetadata: [broken\n---\n\nRevised.", false},
		{"shared", "---\nname: &name travel\ncustom: *name\n---\nOriginal.", "Revised.", "---\nname: &name travel\ncustom: *name\n---\nRevised.", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			name := "plain-note.md"
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, []byte(tc.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			card := readMemoryCardNote(tc.raw).card(name, tc.raw, "")
			if card.EditMetadata != tc.editMeta || strings.Contains(card.Body, "metadata:") {
				t.Fatalf("unexpected card: %+v", card)
			}
			if !tc.editMeta {
				title := "New title"
				if _, err := EditMemoryCard(dir, name, assistantwire.MemoryEdit{Revision: card.Revision, Title: &title}); !memoryCardCode(err, assistantwire.MemoryMetadataUnavailable) {
					t.Fatalf("metadata update: %v", err)
				}
			}
			out, err := EditMemoryCard(dir, name, assistantwire.MemoryEdit{Revision: card.Revision, Body: &tc.edit})
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != tc.want || out.(MemoryFile).Card.Body != tc.edit {
				t.Fatalf("saved %q and projected %+v, read error %v", data, out, err)
			}
		})
	}
}

func memoryCardCode(err error, code string) bool {
	var refusal *rpc.Error
	return errors.As(err, &refusal) && refusal.Code == code
}
