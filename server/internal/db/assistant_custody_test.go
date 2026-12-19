package db

import (
	"encoding/json"
	"testing"
)

func TestCustodyRecordsReplaceAndList(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	if got, err := d.Custody(ctx, "box", "child"); err != nil || got != nil {
		t.Fatalf("an agent with no record: %+v, %v", got, err)
	}
	put := func(r CustodyRow) {
		t.Helper()
		if err := d.PutCustody(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	put(CustodyRow{ChildMachine: "box", ChildSession: "child", ParentKind: CustodyParentConversation,
		ParentSession: "space-conversation", Origin: "a2a", A2ATaskID: "task_1",
		ResolvedLaunch: json.RawMessage(`{"machine_id":"box","runtime":"claude","channel":"gw-alpha","capability":"readonly"}`)})
	put(CustodyRow{ChildMachine: "box", ChildSession: "helper", ParentKind: CustodyParentAgent,
		ParentMachine: "box", ParentSession: "child", Origin: "spawned", TodoID: "todo_1"})
	got, err := d.Custody(ctx, "box", "child")
	if err != nil || got == nil || got.ParentKind != CustodyParentConversation || got.ParentSession != "space-conversation" ||
		got.ParentMachine != "" || got.Origin != "a2a" || got.A2ATaskID != "task_1" || len(got.ResolvedLaunch) == 0 || got.UpdatedAt.IsZero() {
		t.Fatalf("stored record: %+v, %v", got, err)
	}

	// A transfer names the new parent and keeps how the agent was started and its resolved launch.
	put(CustodyRow{ChildMachine: "box", ChildSession: "child", ParentKind: CustodyParentConversation, ParentSession: "main"})
	got, err = d.Custody(ctx, "box", "child")
	if err != nil || got == nil || got.ParentSession != "main" || got.Origin != "a2a" || got.A2ATaskID != "task_1" || len(got.ResolvedLaunch) == 0 {
		t.Fatalf("transferred record: %+v, %v", got, err)
	}

	children, err := d.CustodyChildren(ctx, "box", "child")
	if err != nil || len(children) != 1 || children[0].ChildSession != "helper" || children[0].TodoID != "todo_1" {
		t.Fatalf("children of the agent: %+v, %v", children, err)
	}
	children, err = d.CustodyChildren(ctx, "", "main")
	if err != nil || len(children) != 1 || children[0].ChildSession != "child" {
		t.Fatalf("children of main: %+v, %v", children, err)
	}

	for _, bad := range []CustodyRow{
		{ChildSession: "x", ParentKind: CustodyParentConversation, ParentSession: "main"},
		{ChildMachine: "box", ChildSession: "x", ParentKind: CustodyParentConversation},
		{ChildMachine: "box", ChildSession: "x", ParentKind: "owner", ParentSession: "main"},
	} {
		if err := d.PutCustody(ctx, bad); err == nil {
			t.Errorf("stored an incomplete record %+v", bad)
		}
	}
}
