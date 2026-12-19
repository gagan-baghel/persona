package briefingadapt

import (
	"encoding/json"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
	"strings"
	"testing"
	"time"
)

func TestCardLinksBriefProjection(t *testing.T) {
	links := []proto.TodoCardLink{{Label: "Search", URL: "https://example.com/search"}, {Label: "API", URL: "https://example.com/api"}}
	r := &Runner{}
	body := r.Body(&modapi.BriefSnapshot{At: time.Now(), Accept: []modapi.BriefBoardRow{{ID: "task", Asked: time.Now()}}, Asks: map[string]modapi.BriefAsk{"task": {Links: links}}}, "Brief")
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	for _, link := range links {
		if !strings.Contains(string(raw), link.Label) || !strings.Contains(string(raw), link.URL) {
			t.Fatalf("brief lost %+v: %s", link, raw)
		}
	}
	if len(body.Accept) != 1 || len(body.Accept[0].Links) != 2 {
		t.Fatalf("brief links lost: %+v", body.Accept)
	}
}
