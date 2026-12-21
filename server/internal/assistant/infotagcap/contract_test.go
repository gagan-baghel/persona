package infotagcap_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/infotagcap"
)

type tagModel struct {
	answer string
	err    error
	system []string
	user   []string
}

func (m *tagModel) JSON(_ context.Context, system, user string, out any) error {
	m.system, m.user = append(m.system, system), append(m.user, user)
	if m.err != nil {
		return m.err
	}
	return json.Unmarshal([]byte(m.answer), out)
}

func TestInfoTagPrompt(t *testing.T) {
	ctx := context.Background()
	m := &tagModel{answer: `{"categories":["Finance","someday","emotion","finance"," legal_id "]}`}
	known := []string{"finance", "emotion", "legal_id", "health"}
	got, err := infotagcap.TagInfoWith(ctx, m, "qa: a placeholder turn about a monthly budget", nil, known)
	if err != nil || !slices.Equal(got, []string{"emotion", "finance", "legal_id"}) {
		t.Fatalf("tagged %v, %v", got, err)
	}
	if _, err := infotagcap.TagInfoWith(ctx, m, "qa: another placeholder", []string{"health", "finance"}, known); err != nil {
		t.Fatal(err)
	}
	golden(t, "info_tag", m.system[0])
	golden(t, "info_tag.focus", m.system[1])
	for _, want := range []string{
		"not system or service health checks",
		"about the owner or people in their life",
		"private personal opinions about specific people",
		"Exclude workplace collaboration",
		"account pools",
		"quota pools",
		"pay-as-you-go metering",
		"routine system inspections",
		"system architecture",
		"reports to Jordan",
		"parent's checkup",
	} {
		if !strings.Contains(m.system[0], want) {
			t.Errorf("info_tag prompt missing guard phrase %q", want)
		}
	}
	if strings.Contains(m.system[0], "friends or colleagues, and opinions about specific people") {
		t.Error("info_tag prompt must not broadly classify colleague relationships/opinions as personal relationships")
	}
	if m.user[0] != "qa: a placeholder turn about a monthly budget" {
		t.Errorf("user message = %q", m.user[0])
	}
	m.answer = `{"categories":[]}`
	if got, err := infotagcap.TagInfoWith(ctx, m, "qa: general", nil, known); err != nil || len(got) != 0 {
		t.Errorf("general text = %v, %v", got, err)
	}
	m.err = errors.New("qa: model down")
	if _, err := infotagcap.TagInfoWith(ctx, m, "qa: general", nil, known); err == nil {
		t.Error("a failed call tags nothing and says so")
	}
}

func TestInfoTagTurn(t *testing.T) {
	if got := infotagcap.TurnText("  ask ", " reply  ", 1000); got != "ask\n\nreply" {
		t.Errorf("turn = %q", got)
	}
	if got := infotagcap.TurnText("", "", 1000); got != "" {
		t.Errorf("empty turn = %q", got)
	}
	if n := len([]rune(infotagcap.TurnText("q", string(make([]rune, 2000)), 1000))); n != 1000 {
		t.Errorf("long turn has %d runes", n)
	}
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("..", "testdata", "prompts", name+".golden")
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s differs from %s\n--- got ---\n%s\n--- want ---\n%s", name, path, got, want)
	}
}
