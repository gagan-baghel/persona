package spaceanchor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTPPutOversizedCardReturns413(t *testing.T) {
	c := validCard()
	c.Projects = nil
	c.Boundaries = nil
	c.Relations = []Relation{{From: "people/a", Kind: "owns", To: "projects/p", Basis: strings.Repeat("x", 2100)}}
	body, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPut, "/api/v1/assistant/tracks/space-a/anchors/card-1", bytes.NewReader(body))
	req.SetPathValue("slug", "space-a")
	req.SetPathValue("id", "card-1")
	rec := httptest.NewRecorder()
	h := NewHTTP(func() any { return &contextRepo{} }, func(_ context.Context, slug string) (Space, bool) {
		return Space{Slug: slug}, true
	}, nil, nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413: %s", rec.Code, rec.Body.String())
	}
}

func TestHTTPPutRejectsInvalidRevisionCombinations(t *testing.T) {
	h := NewHTTP(func() any { return &contextRepo{} }, func(_ context.Context, slug string) (Space, bool) {
		return Space{Slug: slug}, true
	}, nil, nil)
	for _, body := range []string{
		`{"title":"T","goal":"G","base_revision":-1}`,
		`{"title":"T","goal":"G","expected_revision":-2}`,
		`{"title":"T","goal":"G","base_revision":3,"expected_revision":4}`,
	} {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/assistant/tracks/space-a/anchors/card-1", strings.NewReader(body))
		req.SetPathValue("slug", "space-a")
		req.SetPathValue("id", "card-1")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("body %s: status %d, want 400", body, rec.Code)
		}
	}
}

func TestHTTPStoreErrorStatuses(t *testing.T) {
	h := HTTP{}
	for _, tc := range []struct {
		err  error
		code int
	}{
		{fmt.Errorf("wrap: %w", ErrTooLarge), http.StatusRequestEntityTooLarge},
		{ErrConflict, http.StatusConflict},
		{ErrNotFound, http.StatusNotFound},
		{ErrLimit, http.StatusBadRequest},
		{fmt.Errorf("%w: field", ErrInvalid), http.StatusBadRequest},
	} {
		rec := httptest.NewRecorder()
		h.storeError(rec, tc.err)
		if rec.Code != tc.code {
			t.Errorf("%v: status %d, want %d", tc.err, rec.Code, tc.code)
		}
	}
}
