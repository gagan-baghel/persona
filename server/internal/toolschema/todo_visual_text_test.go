package toolschema

import (
	"bytes"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
)

// #29214: the text content guidance must survive the provider-facing conversion as well as
// the existing sections/items/type requirements. Portable leaves this clean schema unchanged.
func TestTodoVisualTextContentSurvivesPortable(t *testing.T) {
	in := prompts.Tool("todo_visual").InputSchema
	if problems := Problems(in); len(problems) != 0 {
		t.Fatalf("source schema has provider problems: %v", problems)
	}
	out := Portable(in)
	if !bytes.Equal(out, in) {
		t.Fatal("provider conversion rewrote the clean todo_visual schema")
	}
	if !bytes.Contains(out, []byte(`"text":{"type":["string","object"]`)) {
		t.Fatal("portable schema lost the bindable text content field")
	}
	if !bytes.Contains(out, []byte(`"properties":{"type":{"type":"string"},"text":`)) {
		t.Fatal("portable schema lost component type or text properties")
	}
}
