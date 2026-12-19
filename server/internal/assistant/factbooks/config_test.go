package factbooks

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestCleanConfigsDefaultsAndNormalization(t *testing.T) {
	out, err := CleanConfigs([]assistantwire.FactbookConfig{{Slug: " example-facts "}})
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("len = %d", len(out))
	}
	c := out[0]
	if c.Slug != "example-facts" || c.Title != "example-facts" {
		t.Fatalf("defaults: %+v", c)
	}
	if c.Description != "" || c.ExtensionSelfWrite {
		t.Fatalf("zero values changed: %+v", c)
	}

	raw := `[{"slug":"book-a","title":"Book A","description":"  note  ","extension_self_write":true,"allowed_extensions":[" ext-a ","ext-b"]}]`
	var in []assistantwire.FactbookConfig
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatal(err)
	}
	out, err = CleanConfigs(in)
	if err != nil {
		t.Fatalf("clean with allowlist: %v", err)
	}
	if got := out[0].AllowedExtensions; len(got) != 2 || got[0] != "ext-a" || got[1] != "ext-b" {
		t.Fatalf("allowlist not trimmed: %v", got)
	}
	b, _ := json.Marshal(out[0])
	for _, field := range []string{`"slug"`, `"title"`, `"extension_self_write"`, `"allowed_extensions"`, `"scope"`} {
		if !strings.Contains(string(b), field) {
			t.Errorf("FactbookConfig JSON lacks %s: %s", field, b)
		}
	}
}

func TestCleanConfigsRejects(t *testing.T) {
	valid := func() assistantwire.FactbookConfig {
		return assistantwire.FactbookConfig{Slug: "ok-book", Title: "OK"}
	}
	cases := map[string]assistantwire.FactbookConfig{
		"empty slug":           {Slug: "   ", Title: "x"},
		"path slug":            {Slug: "../books", Title: "x"},
		"upper slug":           {Slug: "Books", Title: "x"},
		"slug too long":        {Slug: strings.Repeat("a", 65), Title: "x"},
		"title too long":       {Slug: "ok", Title: strings.Repeat("t", 121)},
		"description long":     {Slug: "ok", Title: "x", Description: strings.Repeat("d", 2001)},
		"bad executor":         {Slug: "ok", Title: "x", Scope: assistantwire.RulebookScope{Executor: "owner"}},
		"any without personal": {Slug: "ok", Title: "x", Scope: assistantwire.RulebookScope{Executor: "any"}},
		"bad allowlist id":     {Slug: "ok", Title: "x", AllowedExtensions: []string{"Bad ID"}},
		"allowlist too many": func() assistantwire.FactbookConfig {
			c := valid()
			for i := 0; i < MaxAllowedExtensions+1; i++ {
				c.AllowedExtensions = append(c.AllowedExtensions, "ext-"+strings.Repeat("a", 2)+string(rune('a'+i%26)))
			}
			return c
		}(),
		"duplicate allowlist": {Slug: "ok", Title: "x", AllowedExtensions: []string{"ext-a", "ext-a"}},
	}
	for name, c := range cases {
		if _, err := CleanConfigs([]assistantwire.FactbookConfig{c}); err == nil {
			t.Errorf("%s: accepted invalid config", name)
		}
	}
	if _, err := CleanConfigs([]assistantwire.FactbookConfig{
		{Slug: "same", Title: "a"}, {Slug: "same", Title: "b"},
	}); err == nil {
		t.Error("duplicate slug accepted")
	}
	if _, err := CleanConfigs(make([]assistantwire.FactbookConfig, MaxBooks+1)); err == nil {
		t.Error("more than MaxBooks accepted")
	}
	// A valid "any" scope with personal is accepted.
	if _, err := CleanConfigs([]assistantwire.FactbookConfig{{
		Slug: "personal-book", Title: "P",
		Scope: assistantwire.RulebookScope{Executor: "any", Personal: true},
	}}); err != nil {
		t.Fatalf("any+personal rejected: %v", err)
	}
}

func TestSelfWriteAllowed(t *testing.T) {
	book := assistantwire.FactbookConfig{Slug: "b", ExtensionSelfWrite: true}
	if !SelfWriteAllowed(book, "ext-a") {
		t.Error("switch on with empty allowlist should allow any authenticated extension")
	}
	if SelfWriteAllowed(assistantwire.FactbookConfig{Slug: "b"}, "ext-a") {
		t.Error("switch off must deny")
	}
	if SelfWriteAllowed(book, "") {
		t.Error("empty extension id must deny")
	}
	book.AllowedExtensions = []string{"ext-a", "ext-b"}
	if !SelfWriteAllowed(book, "ext-b") {
		t.Error("allowlisted extension denied")
	}
	if SelfWriteAllowed(book, "ext-c") {
		t.Error("non-allowlisted extension allowed")
	}
	off := book
	off.ExtensionSelfWrite = false
	if SelfWriteAllowed(off, "ext-a") {
		t.Error("allowlist must not override the master switch")
	}
}
