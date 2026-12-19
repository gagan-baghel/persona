package models

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestMainExecutionSettingsUseIndependentRevisionAndReset(t *testing.T) {
	s, _ := pickFixture(t)
	shared := assistantwire.ModelBinding{Provider: "launcher.gw", Model: "shared-model", Effort: "low"}
	setModel(t, s, "assistant", shared)
	p := purposeOf(t, s, PurposeMain)
	if p.Parent != "assistant" || p.CategoryID != "assistant" || p.Launch != "headless" || len(p.Fields) == 0 {
		t.Fatalf("main has no independent editor: %+v", p)
	}
	body := fmt.Sprintf(`{"revision":%d,"provider":"launcher.gw","model":"main-model","effort":"high"}`, p.Revision)
	if r := modelRequest(s, "PATCH", PurposeMain, body); r.Code != http.StatusOK {
		t.Fatalf("main save: %d %s", r.Code, r.Body.String())
	}
	if r := modelRequest(s, "PATCH", PurposeMain, body); r.Code != http.StatusConflict {
		t.Fatalf("stale main revision accepted: %d %s", r.Code, r.Body.String())
	}
	for _, invalid := range []string{`"bad model"`, `"invalid\neffort"`} {
		p = purposeOf(t, s, PurposeMain)
		field := "model"
		if invalid == `"invalid\neffort"` {
			field = "effort"
		}
		r := modelRequest(s, "PATCH", PurposeMain, fmt.Sprintf(`{"revision":%d,%q:%s}`, p.Revision, field, invalid))
		if r.Code != http.StatusBadRequest {
			t.Fatalf("invalid %s accepted: %d %s", field, r.Code, r.Body.String())
		}
	}
	p = purposeOf(t, s, PurposeMain)
	if r := modelRequest(s, "PATCH", PurposeMain, fmt.Sprintf(`{"revision":%d,"effort":"low"}`, p.Revision)); r.Code != http.StatusOK {
		t.Fatalf("sparse patch: %d %s", r.Code, r.Body.String())
	}
	if got, _ := s.ResolveModel(context.Background(), PurposeMain); got.Provider != "launcher.gw" || got.Model != "main-model" || got.Effort != "low" {
		t.Fatalf("sparse patch lost fields: %+v", got)
	}
	if got, _ := s.ResolveModel(context.Background(), "assistant"); got != shared {
		t.Fatalf("main edit changed shared defaults: %+v", got)
	}
	p = purposeOf(t, s, PurposeMain)
	if r := modelRequest(s, "PATCH", PurposeMain, fmt.Sprintf(`{"revision":%d,"provider":null,"model":null,"effort":null}`, p.Revision)); r.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", r.Code, r.Body.String())
	}
	if got, err := s.ResolveModel(t.Context(), PurposeMain); err != nil || got != shared {
		t.Fatalf("reset fallback: %+v %v", got, err)
	}
}

func TestConcurrentMainAndSharedDefaultEditsDoNotOverwriteEachOther(t *testing.T) {
	s, _ := pickFixture(t)
	setModel(t, s, PurposeMain, assistantwire.ModelBinding{Provider: "launcher.gw", Model: "main-model", Effort: "high"})
	main, shared := purposeOf(t, s, PurposeMain), purposeOf(t, s, "assistant")
	results := make(chan int, 2)
	go func() {
		results <- modelRequest(s, "PATCH", PurposeMain, fmt.Sprintf(`{"revision":%d,"effort":"low"}`, main.Revision)).Code
	}()
	go func() {
		results <- modelRequest(s, "PATCH", "assistant", fmt.Sprintf(`{"revision":%d,"model":"new-shared"}`, shared.Revision)).Code
	}()
	for range 2 {
		if code := <-results; code != http.StatusOK {
			t.Fatalf("concurrent edit: %d", code)
		}
	}
	if got, _ := s.ResolveModel(t.Context(), PurposeMain); got.Model != "main-model" || got.Effort != "low" {
		t.Fatalf("main edit lost: %+v", got)
	}
	if got, _ := s.ResolveModel(t.Context(), "assistant"); got.Model != "new-shared" {
		t.Fatalf("shared edit lost: %+v", got)
	}
}
