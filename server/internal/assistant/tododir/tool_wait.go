package tododir

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/db"
)

// WaitingKind checks an optional waiting_kind: "", "owner_decision", "owner_action" or "external" (#21058).
func WaitingKind(k string) (string, error) {
	trimmed := strings.TrimSpace(k)
	return trimmed, db.ValidateTodoWaitingKind(trimmed)
}

// WaitingPlan reads todo_create's waiting_kind and waiting_on into the plan's fields, nil where nothing is recorded.
func WaitingPlan(kind, on string) (*string, *string, error) {
	kind, err := WaitingKind(kind)
	if err != nil {
		return nil, nil, err
	}
	on = strings.TrimSpace(on)
	if err := db.ValidateTodoWaiting(kind, on); err != nil {
		return nil, nil, err
	}
	return nonEmpty(kind), nonEmpty(on), nil
}

// ExternalWait reads the waiting_on of task_create and task_update: what the task waits for outside it (a deploy, a
// reply), saved as an external wait, which the task pages show as Waiting. An empty text clears the task's wait. The
// edit changes nothing when on is nil (the argument was not given).
func ExternalWait(on *string) (db.TodoEdit, error) {
	if on == nil {
		return db.TodoEdit{}, nil
	}
	text, kind := strings.TrimSpace(*on), ""
	if text != "" {
		kind = db.WaitingKindExternal
	}
	if err := db.ValidateTodoWaiting(kind, text); err != nil {
		return db.TodoEdit{}, err
	}
	return db.TodoEdit{WaitingKind: &kind, WaitingOn: &text}, nil
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// UnknownArgs names, sorted, the top-level arguments of a tool call that the tool's argument struct read does not
// have; nil when it reads them all or args is no object. A tool that would drop them unsaid says them instead
// (NotSaved), so its caller cannot report a field the tool never saved, a made-up "status" say.
func UnknownArgs(args json.RawMessage, read any) []string {
	var got map[string]json.RawMessage
	if json.Unmarshal(args, &got) != nil {
		return nil
	}
	known := map[string]bool{}
	argNames(reflect.TypeOf(read), known)
	var out []string
	for name := range got {
		if !known[strings.ToLower(name)] { // encoding/json matches names regardless of case
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// argNames adds the JSON names of t's fields to known, those of embedded structs too.
func argNames(t reflect.Type, known map[string]bool) {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || t.Kind() != reflect.Struct {
		return
	}
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case name == "-":
		case f.Anonymous && name == "":
			argNames(f.Type, known)
		case name != "":
			known[strings.ToLower(name)] = true
		case f.IsExported():
			known[strings.ToLower(f.Name)] = true
		}
	}
}

// NotSaved is the start of a refusal or the end of a receipt naming arguments the tool has no field for, "" for none.
func NotSaved(unknown []string) string {
	if len(unknown) == 0 {
		return ""
	}
	return "Not saved (this tool has no such field): " + strings.Join(unknown, ", ") + ". "
}

// StatusUnavailable is the canonical English receipt value when the post-write readback could not read the task back.
// It is a signal for the assistant to make one bounded read, not a claim that the write was not saved.
const StatusUnavailable = "unavailable"

// SavedReceipt is what a to-do tool's receipt ends with: the status the owner now sees for the to-do, and the
// arguments it did not save. status is the page-aligned status (or StatusUnavailable when the readback failed); an
// empty status omits the line entirely. A reply can then say only what was saved.
func SavedReceipt(status string, unknown []string) string {
	out := ""
	if status != "" {
		out = "\nStatus the owner sees: " + status
	}
	if note := strings.TrimSpace(NotSaved(unknown)); note != "" {
		out += "\n" + note
	}
	return out
}

// ReceiptMarkdownLink gives the assistant a safely formatted link it can use in a reply.
func ReceiptMarkdownLink(title, url string) string {
	if target, ok := botcard.NormalizeVisualURL(url); ok {
		return "[" + botcard.EscapeMarkdownSafe(title) + "](" + target + ")"
	}
	return ""
}

// AppendReceiptLink adds a link after the existing creation receipt.
func AppendReceiptLink(receipt, title, url string) string {
	if link := ReceiptMarkdownLink(title, url); link != "" {
		return receipt + "\nLink: " + link
	}
	return receipt
}

// PlanReceiptLinks adds a separate list so the plan's existing task rows can still be parsed.
func PlanReceiptLinks(links []string) string {
	if len(links) == 0 {
		return ""
	}
	return "\nTo-do links:\n- " + strings.Join(links, "\n- ")
}

// TaskReply is a task tool's reply: the task as written and the status the owner now sees for it (SavedReceipt's).
func TaskReply(written assistantwire.TaskWriteReply, status string) (string, error) {
	raw, err := json.Marshal(struct {
		assistantwire.TaskWriteReply
		Status string `json:"status,omitempty"`
	}{written, status})
	return string(raw), err
}
