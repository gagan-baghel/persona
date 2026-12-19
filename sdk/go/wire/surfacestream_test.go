package wire

import (
	"encoding/json"
	"testing"
)

func TestSurfaceReducerStreamProtocol2LifecycleAndReadOnlyLock(t *testing.T) {
	r := NewSurfaceReducer("surf_1")
	if !r.ReadOnly() {
		t.Fatal("fresh reducer must be read-only")
	}

	// 1. surface_begin opens streaming surface in read-only mode.
	if err := r.ApplyJSON([]byte(`{
		"op":"surface_begin","protocol":2,"surface_id":"surf_1","seq":1,"ui_version":14,
		"title":"Decode Sim","fallback":"Batch=32 is memory-bound","display_mode":"inline",
		"model":{"batch":32,"weights_gb":14,"tmp":"dropme"}
	}`)); err != nil {
		t.Fatalf("surface_begin: %v", err)
	}
	if r.State != SurfaceStateStreaming || !r.ReadOnly() {
		t.Fatalf("after begin: state=%q readonly=%v", r.State, r.ReadOnly())
	}

	// Persistent reply/open actions are strictly locked while streaming, while local Action.set is allowed.
	replyAct := &Action{ID: "ask", Reply: "continue"}
	openAct := &Action{ID: "link", Open: "https://example.com"}
	setAct := &Action{ID: "local", Set: &SetActionTarget{AdditionalProperties: map[string]json.RawMessage{"batch": json.RawMessage(`256`)}}}
	if r.CanExecuteAction(replyAct) || r.CanExecuteAction(openAct) {
		t.Fatal("persistent reply/open actions must be blocked while streaming")
	}
	if !r.CanExecuteAction(setAct) {
		t.Fatal("local Action.set should be permitted while streaming")
	}

	// 2. patch_model applies RFC 7396 Merge Patch (updates batch, deletes tmp via null).
	if err := r.ApplyJSON([]byte(`{
		"op":"patch_model","protocol":2,"surface_id":"surf_1","seq":2,
		"patch":{"batch":128,"tmp":null}
	}`)); err != nil {
		t.Fatalf("patch_model: %v", err)
	}

	// Non-monotonic seq must be rejected.
	if err := r.ApplyJSON([]byte(`{
		"op":"patch_model","protocol":2,"surface_id":"surf_1","seq":2,
		"patch":{"batch":256}
	}`)); err == nil {
		t.Fatal("expected duplicate seq to be rejected")
	}

	// Prototype-chain key in patch_model must be rejected.
	if err := r.ApplyJSON([]byte(`{
		"op":"patch_model","protocol":2,"surface_id":"surf_1","seq":3,
		"patch":{"__proto__":{"polluted":true}}
	}`)); err == nil {
		t.Fatal("expected __proto__ in patch_model to be rejected")
	}

	// 3. patch_section and patch_item build the tree atomically.
	if err := r.ApplyJSON([]byte(`{
		"op":"patch_section","protocol":2,"surface_id":"surf_1","seq":3,"section_key":"main","title":"Metrics"
	}`)); err != nil {
		t.Fatalf("patch_section: %v", err)
	}
	if err := r.ApplyJSON([]byte(`{
		"op":"patch_item","protocol":2,"surface_id":"surf_1","seq":4,"section_key":"main","item_key":"picker",
		"item":{"type":"control_bar","key":"picker","kind":"pills","bind":"batch","options":[{"label":"32","value":32},{"label":"128","value":128}]}
	}`)); err != nil {
		t.Fatalf("patch_item picker: %v", err)
	}
	if err := r.ApplyJSON([]byte(`{
		"op":"patch_item","protocol":2,"surface_id":"surf_1","seq":5,"section_key":"main","item_key":"cta",
		"item":{"type":"button","key":"cta","title":"Analyze","action":{"id":"ask","reply":"Analyze batch","values":{"b":{"$expr":["fmt","{0}",["get","batch"]]}}}}
	}`)); err != nil {
		t.Fatalf("patch_item cta: %v", err)
	}

	// 4. surface_commit without registered:true passes CheckAssistantView but keeps ReadOnly until registration.
	if err := r.ApplyJSON([]byte(`{
		"op":"surface_commit","protocol":2,"surface_id":"surf_1","seq":6
	}`)); err != nil {
		t.Fatalf("surface_commit: %v", err)
	}
	if r.State != SurfaceStateCommitted || !r.ReadOnly() {
		t.Fatalf("unregistered commit must remain readonly: state=%q readonly=%v", r.State, r.ReadOnly())
	}
	if r.CanExecuteAction(replyAct) {
		t.Fatal("persistent reply must remain locked before durable registration")
	}

	// Verify RFC 7396 null deletion removed "tmp" and kept "batch": 128.
	if _, hasTmp := r.CommittedView().Model.AdditionalProperties["tmp"]; hasTmp {
		t.Fatal("expected RFC 7396 null patch to delete model.tmp")
	}

	// 5. Durable registration lifts read-only lock.
	if err := r.MarkRegistered("view_surf_1", 1); err != nil {
		t.Fatalf("MarkRegistered: %v", err)
	}
	if r.ReadOnly() || !r.CanExecuteAction(replyAct) || !r.CanExecuteAction(openAct) {
		t.Fatal("expected read-only lock to lift after MarkRegistered")
	}
}

func TestSurfaceReducerAbortsOnInvalidCommit(t *testing.T) {
	r := NewSurfaceReducer("surf_bad")
	if err := r.ApplyJSON([]byte(`{
		"op":"surface_begin","protocol":2,"surface_id":"surf_bad","seq":1,"ui_version":14,
		"fallback":"Safe fallback text"
	}`)); err != nil {
		t.Fatal(err)
	}
	// Add a secret field (valid Component schema, forbidden by CheckAssistantView).
	if err := r.ApplyJSON([]byte(`{
		"op":"patch_item","protocol":2,"surface_id":"surf_bad","seq":2,"section_key":"s","item_key":"pw",
		"item":{"type":"field","key":"pw","name":"pw","label":"Password","kind":"secret"}
	}`)); err != nil {
		t.Fatal(err)
	}
	if err := r.ApplyJSON([]byte(`{
		"op":"surface_commit","protocol":2,"surface_id":"surf_bad","seq":3,"registered":true
	}`)); err == nil {
		t.Fatal("expected surface_commit with secret field to fail CheckAssistantView")
	}
	if r.State != SurfaceStateAborted || !r.ReadOnly() || r.Fallback() != "Safe fallback text" {
		t.Fatalf("expected aborted readonly state with fallback, got state=%q readonly=%v fallback=%q",
			r.State, r.ReadOnly(), r.Fallback())
	}
}

func TestSurfaceReducerPatchSectionReorderAndPreserveFields(t *testing.T) {
	r := NewSurfaceReducer("surf_order")
	frames := []string{
		`{"op":"surface_begin","protocol":2,"surface_id":"surf_order","seq":1,"ui_version":14,"fallback":"Order test"}`,
		`{"op":"patch_section","protocol":2,"surface_id":"surf_order","seq":2,"section_key":"a","title":"Alpha","footer":"Foot A"}`,
		`{"op":"patch_section","protocol":2,"surface_id":"surf_order","seq":3,"section_key":"b","title":"Beta","footer":"Foot B"}`,
		`{"op":"patch_section","protocol":2,"surface_id":"surf_order","seq":4,"section_key":"c","title":"Gamma","footer":"Foot C"}`,
		// Reorder-only patch on existing section c (omitting title/footer) moves c before a and keeps Gamma/Foot C.
		`{"op":"patch_section","protocol":2,"surface_id":"surf_order","seq":5,"section_key":"c","before_section":"a"}`,
		// Self-reference before_section must be a safe no-op and preserve title/footer.
		`{"op":"patch_section","protocol":2,"surface_id":"surf_order","seq":6,"section_key":"c","before_section":"c"}`,
		// Nonexistent before_section must be a safe no-op and preserve title/footer.
		`{"op":"patch_section","protocol":2,"surface_id":"surf_order","seq":7,"section_key":"a","before_section":"nonexistent"}`,
		// Forward reorder: move c (currently index 0) before b (currently index 2) while updating only footer.
		`{"op":"patch_section","protocol":2,"surface_id":"surf_order","seq":8,"section_key":"c","before_section":"b","footer":"Foot C2"}`,
		// Add items and reorder an existing item within section a.
		`{"op":"patch_item","protocol":2,"surface_id":"surf_order","seq":9,"section_key":"a","item_key":"i1","item":{"type":"text","key":"i1","text":"one"}}`,
		`{"op":"patch_item","protocol":2,"surface_id":"surf_order","seq":10,"section_key":"a","item_key":"i2","item":{"type":"text","key":"i2","text":"two"}}`,
		`{"op":"patch_item","protocol":2,"surface_id":"surf_order","seq":11,"section_key":"a","item_key":"i2","before_item":"i1","item":{"type":"text","key":"i2","text":"two-moved"}}`,
	}
	for i, raw := range frames {
		if err := r.ApplyJSON([]byte(raw)); err != nil {
			t.Fatalf("frame %d (%s): %v", i+1, raw, err)
		}
	}

	view, err := r.BuildView()
	if err != nil {
		t.Fatalf("BuildView: %v", err)
	}
	if len(view.Sections) != 3 {
		t.Fatalf("expected 3 sections, got %d", len(view.Sections))
	}
	gotOrder := []string{view.Sections[0].Key, view.Sections[1].Key, view.Sections[2].Key}
	wantOrder := []string{"a", "c", "b"}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("section order = %v, want %v", gotOrder, wantOrder)
		}
	}
	if view.Sections[0].Title != "Alpha" || view.Sections[0].Footer != "Foot A" {
		t.Fatalf("section a lost fields: %+v", view.Sections[0])
	}
	if view.Sections[1].Title != "Gamma" || view.Sections[1].Footer != "Foot C2" {
		t.Fatalf("section c mismatch: got title=%q footer=%q, want Gamma / Foot C2", view.Sections[1].Title, view.Sections[1].Footer)
	}
	if view.Sections[2].Title != "Beta" || view.Sections[2].Footer != "Foot B" {
		t.Fatalf("section b lost fields: %+v", view.Sections[2])
	}
	if len(view.Sections[0].Items) != 2 || view.Sections[0].Items[0].Key != "i2" || view.Sections[0].Items[0].Text != "two-moved" || view.Sections[0].Items[1].Key != "i1" {
		t.Fatalf("section a items not reordered: %+v", view.Sections[0].Items)
	}
}

func TestSurfaceReducerRejectedPatchItemDoesNotLeakEmptySection(t *testing.T) {
	r := NewSurfaceReducer("surf_atomic")
	if err := r.ApplyJSON([]byte(`{
		"op":"surface_begin","protocol":2,"surface_id":"surf_atomic","seq":1,"ui_version":14,
		"fallback":"Atomic fallback"
	}`)); err != nil {
		t.Fatalf("surface_begin: %v", err)
	}

	// Each invalid patch_item targets a brand-new section_key and must fail without creating a phantom section.
	rejected := []SurfaceStreamFrame{
		{
			Op:         SurfaceStreamFramePatchItem,
			Protocol:   SurfaceStreamProtocol,
			SurfaceID:  "surf_atomic",
			Seq:        2,
			SectionKey: "missing_item",
			ItemKey:    "i1",
		},
		{
			Op:         SurfaceStreamFramePatchItem,
			Protocol:   SurfaceStreamProtocol,
			SurfaceID:  "surf_atomic",
			Seq:        2,
			SectionKey: "key_mismatch",
			ItemKey:    "i1",
			Item:       &Component{Type: ComponentText, Key: "other", Text: "hello"},
		},
		{
			Op:         SurfaceStreamFramePatchItem,
			Protocol:   SurfaceStreamProtocol,
			SurfaceID:  "surf_atomic",
			Seq:        2,
			SectionKey: "invalid_component",
			ItemKey:    "i1",
			Item:       &Component{Type: "not_a_component", Key: "i1"},
		},
	}
	for _, frame := range rejected {
		if err := r.Apply(frame); err == nil {
			t.Fatalf("section %q: expected invalid patch_item to be rejected", frame.SectionKey)
		}
	}

	view, err := r.BuildView()
	if err != nil {
		t.Fatalf("BuildView: %v", err)
	}
	if len(view.Sections) != 0 {
		t.Fatalf("rejected patch_item frames leaked %d empty section(s): %+v", len(view.Sections), view.Sections)
	}

	// A subsequent valid item and surface_commit must succeed cleanly.
	if err := r.ApplyJSON([]byte(`{
		"op":"patch_item","protocol":2,"surface_id":"surf_atomic","seq":2,"section_key":"main","item_key":"ok",
		"item":{"type":"text","key":"ok","text":"Ready"}
	}`)); err != nil {
		t.Fatalf("valid patch_item: %v", err)
	}
	if err := r.ApplyJSON([]byte(`{
		"op":"surface_commit","protocol":2,"surface_id":"surf_atomic","seq":3
	}`)); err != nil {
		t.Fatalf("surface_commit failed after rejected patch_item: %v", err)
	}
	if r.State != SurfaceStateCommitted || len(r.CommittedView().Sections) != 1 || r.CommittedView().Sections[0].Key != "main" {
		t.Fatalf("unexpected committed state: state=%q sections=%+v", r.State, r.CommittedView())
	}
}

func TestSurfaceReducerCanExecuteActionEnforcesSingleKindAndReadOnlyLock(t *testing.T) {
	r := NewSurfaceReducer("surf_action_gate")
	if err := r.ApplyJSON([]byte(`{
		"op":"surface_begin","protocol":2,"surface_id":"surf_action_gate","seq":1,"ui_version":14,
		"fallback":"Action gate test","model":{"x":0}
	}`)); err != nil {
		t.Fatalf("surface_begin: %v", err)
	}
	// Stream a button carrying a compound set+reply action (valid Component JSON schema,
	// mutual exclusion is only enforced later by CheckAssistantView at surface_commit).
	if err := r.ApplyJSON([]byte(`{
		"op":"patch_item","protocol":2,"surface_id":"surf_action_gate","seq":2,"section_key":"main","item_key":"btn",
		"item":{"type":"button","key":"btn","title":"Go","action":{"id":"a1","set":{"x":1},"reply":"side effect"}}
	}`)); err != nil {
		t.Fatalf("patch_item compound action: %v", err)
	}
	view, err := r.BuildView()
	if err != nil {
		t.Fatalf("BuildView: %v", err)
	}
	streamedAct := view.Sections[0].Items[0].Action
	if r.CanExecuteAction(streamedAct) {
		t.Fatal("compound set+reply action streamed via patch_item must be blocked while streaming")
	}

	setMap := &SetActionTarget{AdditionalProperties: map[string]json.RawMessage{"x": json.RawMessage(`1`)}}
	invalidActions := []struct {
		name string
		act  *Action
	}{
		{"set+reply", &Action{ID: "sr", Set: setMap, Reply: "send"}},
		{"set+open", &Action{ID: "so", Set: setMap, Open: "https://example.com"}},
		{"set+push", &Action{ID: "spu", Set: setMap, Push: &Push{Page: "detail"}}},
		{"set+pop", &Action{ID: "spo", Set: setMap, Pop: true}},
		{"set+submit", &Action{ID: "ss", Set: setMap, Submit: true}},
		{"set+confirm", &Action{ID: "sc", Set: setMap, Confirm: "Proceed?"}},
		{"reply+open", &Action{ID: "ro", Reply: "send", Open: "https://example.com"}},
		{"open+submit", &Action{ID: "os", Open: "https://example.com", Submit: true}},
		{"push+submit", &Action{ID: "pus", Push: &Push{Page: "detail"}, Submit: true}},
		{"empty action", &Action{ID: "empty"}},
		{"empty set map", &Action{ID: "empty_set", Set: &SetActionTarget{AdditionalProperties: map[string]json.RawMessage{}}}},
	}
	for _, tc := range invalidActions {
		if r.CanExecuteAction(tc.act) {
			t.Fatalf("streaming: expected %s action to be rejected", tc.name)
		}
	}

	// Replace with a valid button, commit unregistered, and verify invalid actions remain rejected.
	if err := r.ApplyJSON([]byte(`{
		"op":"patch_item","protocol":2,"surface_id":"surf_action_gate","seq":3,"section_key":"main","item_key":"btn",
		"item":{"type":"button","key":"btn","title":"Go","action":{"id":"a1","reply":"ok"}}
	}`)); err != nil {
		t.Fatalf("patch_item valid button: %v", err)
	}
	if err := r.ApplyJSON([]byte(`{
		"op":"surface_commit","protocol":2,"surface_id":"surf_action_gate","seq":4
	}`)); err != nil {
		t.Fatalf("surface_commit: %v", err)
	}
	for _, tc := range invalidActions {
		if r.CanExecuteAction(tc.act) {
			t.Fatalf("committed unregistered: expected %s action to be rejected", tc.name)
		}
	}
	if !r.CanExecuteAction(&Action{ID: "push", Push: &Push{Page: "detail"}}) || !r.CanExecuteAction(&Action{ID: "pop", Pop: true}) {
		t.Fatal("valid push/pop should be permitted once committed")
	}

	// After durable registration, valid reply/open/set/push/pop pass while invalid/compound actions stay rejected.
	if err := r.MarkRegistered("view_gate", 1); err != nil {
		t.Fatalf("MarkRegistered: %v", err)
	}
	for _, tc := range invalidActions {
		if r.CanExecuteAction(tc.act) {
			t.Fatalf("committed registered: expected %s action to be rejected", tc.name)
		}
	}
	if !r.CanExecuteAction(&Action{ID: "r", Reply: "ok", Submit: true}) {
		t.Fatal("valid reply+submit should be permitted after durable registration")
	}
	if !r.CanExecuteAction(&Action{ID: "s", Set: setMap}) {
		t.Fatal("valid set action should remain permitted after registration")
	}
}
