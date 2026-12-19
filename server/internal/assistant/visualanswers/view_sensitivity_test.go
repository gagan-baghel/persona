package visualanswers

import (
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestClassifyViewSensitivityFailClosedAndSources(t *testing.T) {
	// Zero/unclassified context must fail closed to sensitive.
	if got := classifyViewSensitivity(viewSensitivityContext{}); got != wire.ViewSensitivitySensitive {
		t.Fatalf("empty context got %q, want %q", got, wire.ViewSensitivitySensitive)
	}

	// Explicitly classified benign technical context -> non_sensitive.
	benign := viewSensitivityContext{
		ExplicitlyClassified: true,
		Channel:              "chat",
		Sources:              []string{"public_docs"},
		ToolsUsed:            []string{"view_show"},
		Links:                []string{"https://example.com/roofline"},
	}
	if got := classifyViewSensitivity(benign); got != wire.ViewSensitivityNonSensitive {
		t.Fatalf("benign context got %q, want %q", got, wire.ViewSensitivityNonSensitive)
	}

	// Every sensitive category MUST force sensitive.
	sensitiveCases := []struct {
		name string
		ctx  viewSensitivityContext
	}{
		{"feishu channel", viewSensitivityContext{ExplicitlyClassified: true, Channel: "feishu"}},
		{"lark channel", viewSensitivityContext{ExplicitlyClassified: true, Channel: "lark_dm"}},
		{"mail source", viewSensitivityContext{ExplicitlyClassified: true, Sources: []string{"mail"}}},
		{"local files flag", viewSensitivityContext{ExplicitlyClassified: true, HasLocalFiles: true}},
		{"private KB flag", viewSensitivityContext{ExplicitlyClassified: true, HasPrivateKB: true}},
		{"credentials flag", viewSensitivityContext{ExplicitlyClassified: true, HasCredentials: true}},
		{"personal todos flag", viewSensitivityContext{ExplicitlyClassified: true, HasPersonalTodos: true}},
		{"lark tool", viewSensitivityContext{ExplicitlyClassified: true, ToolsUsed: []string{"lark_messages"}}},
		{"mail tool", viewSensitivityContext{ExplicitlyClassified: true, ToolsUsed: []string{"mail_search"}}},
		{"read_file tool", viewSensitivityContext{ExplicitlyClassified: true, ToolsUsed: []string{"read_file"}}},
		{"kb tool", viewSensitivityContext{ExplicitlyClassified: true, ToolsUsed: []string{"kb_get"}}},
		{"todo tool", viewSensitivityContext{ExplicitlyClassified: true, ToolsUsed: []string{"todo_list"}}},
		{"file link", viewSensitivityContext{ExplicitlyClassified: true, Links: []string{"persona://file/mac/%2Fetc%2Fhosts"}}},
		{"kb link", viewSensitivityContext{ExplicitlyClassified: true, Links: []string{"persona://kb/private/notes.md"}}},
		{"task link", viewSensitivityContext{ExplicitlyClassified: true, Links: []string{"persona://task/todo_1"}}},
	}
	for _, tc := range sensitiveCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyViewSensitivity(tc.ctx); got != wire.ViewSensitivitySensitive {
				t.Fatalf("%s: got %q, want %q", tc.name, got, wire.ViewSensitivitySensitive)
			}
		})
	}

	// View actions referencing persona://kb/... also downgrade to sensitive even if base context was non_sensitive.
	v := &wire.View{
		Fallback: "Open note",
		Sections: []wire.Section{{
			Items: []wire.Component{{
				Type:   wire.ComponentButton,
				Title:  "Open",
				Action: &wire.Action{ID: "open_note", Open: "persona://kb/private.md"},
			}},
		}},
	}
	if got := classifyViewSensitivityForView(v, benign); got != wire.ViewSensitivitySensitive {
		t.Fatalf("view with kb link got %q, want %q", got, wire.ViewSensitivitySensitive)
	}
}
