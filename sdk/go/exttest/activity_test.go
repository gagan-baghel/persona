package exttest_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"
)

func TestActivityReadFromSDK(t *testing.T) {
	manifest := []byte(strings.Replace(string(connectorManifest), `"kb.read"`, `"activity.read:owner_activity"`, 1))
	chat := &exampleChat{}
	host := exttest.Start(t, manifest, exttest.Serve(t, chat.program()))
	from := time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)
	request := wire.ActivityReadParams{Selector: wire.ActivityReadParamsOwnerActivity, From: from, To: from.AddDate(0, 0, 1)}
	host.Answer("activity.read", func(raw json.RawMessage) (any, error) {
		var got wire.ActivityReadParams
		if json.Unmarshal(raw, &got) != nil || got != request {
			return nil, errors.New("wrong activity request")
		}
		return wire.ActivityReadResult{Selector: wire.ActivityReadResultOwnerActivity, Hours: []wire.ActivityHour{{Date: "2026-03-08", Hour: 0, Count: 2}}}, nil
	})
	result, err := chat.hub.ActivityRead(context.Background(), request)
	if err != nil || len(result.Hours) != 1 || result.Hours[0].Count != 2 || result.Truncated {
		t.Fatalf("activity.read: %+v %v", result, err)
	}
	request.Selector = wire.ActivityReadParamsOwnerWords
	var denied *ext.Error
	if _, err := chat.hub.ActivityRead(context.Background(), request); !errors.As(err, &denied) || denied.Code != wire.ErrorCodePermissionDenied {
		t.Fatalf("adjacent grant: %v", err)
	}
}

func TestActivityClosedShapes(t *testing.T) {
	for _, raw := range []string{
		`{"selector":"owner_words","hours":[],"truncated":false}`,
		`{"selector":"owner_words","words":[],"hours":[],"truncated":false}`,
		`{"selector":"meeting_minutes","meetings":[{"title":"Call","at":"2026-01-01T00:00:00Z","transcript":"raw"}],"truncated":false}`,
		`{"selector":"events","events":[],"truncated":false}`,
	} {
		if wire.ValidateJSON("ActivityReadResult", []byte(raw)) == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}
