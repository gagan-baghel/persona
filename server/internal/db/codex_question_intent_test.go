package db

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestCodexQuestionDurableIntent(t *testing.T) {
	d, ctx := open(t), t.Context()
	ix := proto.Interaction{ID: "cxq_durable", MachineID: "studio", SessionID: "native", Kind: proto.IxQuestion, Agent: "codex", ToolName: "request_user_input_async", ToolUseID: "call-reuse", NativeQuestionIndices: []int{1}, Questions: []proto.Question{{Question: "Color?"}}, CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().Add(time.Hour)}
	if err := d.InsertInteraction(ctx, ix); err != nil {
		t.Fatal(err)
	}
	intent := &CodexQuestionIntent{By: "owner", At: time.Now().UTC(), Resolution: proto.Resolution{Answers: map[string]string{"Color?": "Green"}}}
	authorized := *intent
	authorized.InterruptAuthorized = true
	if err := d.SaveCodexQuestionIntent(ctx, ix, &authorized); err == nil {
		t.Fatal("authorized an interrupt without an existing submission")
	}
	for _, wrong := range []string{"machine", "session", "call", "occurrence", "index"} {
		stale := ix
		switch wrong {
		case "machine":
			stale.MachineID = "elsewhere"
		case "session":
			stale.SessionID = "different"
		case "index":
			stale.NativeQuestionIndices = []int{2}
		case "call":
			stale.ToolUseID = "other"
		case "occurrence":
			stale.CreatedAt = ix.CreatedAt.Add(time.Nanosecond)
		}
		if err := d.SaveCodexQuestionIntent(ctx, stale, intent); err == nil {
			t.Fatal("saved intent with incorrect " + wrong)
		}
	}
	if err := d.SaveCodexQuestionIntent(ctx, ix, intent); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveCodexQuestionIntent(ctx, ix, intent); err == nil {
		t.Fatal("duplicate write admitted")
	}
	for _, field := range []string{"answer", "actor", "time"} {
		wrong := authorized
		switch field {
		case "answer":
			wrong.Resolution.Answers = map[string]string{"Color?": "Red"}
		case "actor":
			wrong.By = "another actor"
		case "time":
			wrong.At = intent.At.Add(time.Nanosecond)
		}
		if err := d.SaveCodexQuestionIntent(ctx, ix, &wrong); err == nil {
			t.Fatalf("interrupt changed the original %s", field)
		}
	}
	if err := d.SaveCodexQuestionIntent(ctx, ix, &authorized); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveCodexQuestionIntent(ctx, ix, &authorized); err == nil {
		t.Fatal("repeated interrupt authorization")
	}
	kept, _, err := d.ExpireStaleInteractions(ctx)
	if err != nil || len(kept) != 1 || kept[0].ID != ix.ID {
		t.Fatalf("not preserved on restart: %v %v", kept, err)
	}
	rec, err := d.InteractionRecord(ctx, ix.ID)
	if err != nil || rec.CodexIntent == nil || !rec.CodexIntent.InterruptAuthorized || rec.CodexIntent.Resolution.Answers["Color?"] != "Green" || rec.Resolution != nil {
		t.Fatal("lost intent or declared an unconfirmed answer final")
	}
	if err := d.SaveCodexQuestionIntent(ctx, ix, nil); err != nil {
		t.Fatal(err)
	}
	rec, err = d.InteractionRecord(ctx, ix.ID)
	if err != nil || rec.CodexIntent != nil {
		t.Fatal("preflight refusal did not clear intent")
	}
}
