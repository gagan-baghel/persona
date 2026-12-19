//go:build !persona_core_only && !persona_without_github

package connector_test

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	gh "github.com/nwverse/persona/server/extensions/github"
	"github.com/nwverse/persona/server/internal/connector/conformance"
	"github.com/nwverse/persona/server/internal/connector/conformance/githubtest"
	"github.com/nwverse/persona/server/internal/connectorwire"
	_ "github.com/nwverse/persona/server/internal/modules/all"
	"github.com/nwverse/persona/server/internal/prompts"
)

func init() { githubtest.RunChild() }

// GitHub is one implementation of the connector protocol: what it gives directly, it gives through the wire.
func TestGitHubConformance(t *testing.T) {
	api, _ := githubtest.ArchiveServer(t, githubtest.Yesterday())
	c := githubtest.Open(t, api)
	conformance.Check(t, c)
}

// Every declared kind needs a prompt description.
func TestKindsAreDescribed(t *testing.T) {
	api, _ := githubtest.ArchiveServer(t, githubtest.Yesterday())
	m := githubtest.Open(t, api).Manifest()
	if len(m.Kinds) == 0 {
		t.Fatal("no kinds declared")
	}
	err := connectorwire.CheckKinds(m.Kinds, func(kind string) string {
		return prompts.RenderInboxItem(prompts.InboxItem{Source: "github", Kind: kind})
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestChangesArchiveAThreadOnce(t *testing.T) {
	fixtureDay := githubtest.Yesterday()
	api, requests := githubtest.ArchiveServer(t, fixtureDay)
	c := githubtest.Open(t, api)
	batches, next, more, err := c.Changes(context.Background(), "", 20)
	if err != nil || more || len(batches) != 1 {
		t.Fatalf("%d batches, more %v, %v", len(batches), more, err)
	}
	b := batches[0]
	if b.Chat.ID != "example-org-example-repo-12" || b.Chat.Kind != "pr" || b.Chat.Name != "example-repo#12 Add the example" {
		t.Fatalf("chat %+v", b.Chat)
	}
	var lines []string
	for _, m := range b.Messages {
		lines = append(lines, m.SenderName+"|"+m.Text)
	}
	want := []string{"alice|【Add the example】\n示例描述", "bob|请看一下", "bob|（src/example.go:42）这里要判空", "ci-bot[bot] (bot)|Preview ready.", "me|（review）批准了"}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("messages\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if !b.Messages[len(b.Messages)-1].Mine {
		t.Error("my review is not mine")
	}
	if q := requests()[0]; !strings.Contains(q, "involves%3A%40me+updated%3A%3E%3D") || !strings.Contains(q, "order=asc") {
		t.Errorf("search %s", q)
	}
	var cur gh.ArchiveCursor
	_ = json.Unmarshal([]byte(next), &cur)
	if !cur.Since.Equal(fixtureDay.Add(10*time.Hour)) || cur.Threads["example-org/example-repo#12"].IsZero() {
		t.Fatalf("cursor %s", next)
	}

	// Again from the cursor: nothing new is archived twice, and the comments are asked since the last one.
	batches, _, _, err = c.Changes(context.Background(), next, 20)
	if err != nil || len(batches) != 0 {
		t.Fatalf("again: %d batches, %v", len(batches), err)
	}
	seen := requests()
	if q := seen[len(seen)-1]; !strings.Contains(q, "since="+url.QueryEscape(fixtureDay.Add(10*time.Hour).Format(time.RFC3339))) {
		t.Errorf("not asked since the last message: %s", q)
	}
}
