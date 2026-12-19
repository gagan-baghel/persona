package carrier

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
)

func TestServeCarrierHTTPPropagatesAndReportsShareAuthorities(t *testing.T) {
	inShare := devicewire.ShareAuthority{Issuer: "hub-1", Machine: "desk", Generation: "gen-1"}
	inAssistant := devicewire.AssistantShareAuthority{Issuer: "hub-1", Manager: "carrier", OwnerSubject: "owner-1", BindingRevision: 3}
	raw, err := json.Marshal(assistantwire.HTTPRequest{
		Method:                  http.MethodGet,
		Path:                    "/api/v1/assistant-shares/test",
		ShareAuthority:          &inShare,
		AssistantShareAuthority: &inAssistant,
	})
	if err != nil {
		t.Fatal(err)
	}

	var gotShare devicewire.ShareAuthority
	var gotAssistant devicewire.AssistantShareAuthority
	outShare := devicewire.ShareAuthority{Issuer: "hub-1", Machine: "desk", Generation: "gen-2"}
	outAssistant := devicewire.AssistantShareAuthority{Issuer: "hub-1", Manager: "carrier", OwnerSubject: "owner-1", BindingRevision: 4}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotShare = devicewire.ShareAuthorityOf(r.Context())
		gotAssistant = devicewire.AssistantShareAuthorityOf(r.Context())
		if rep, ok := w.(devicewire.ShareAuthorityReporter); ok {
			rep.SetShareAuthority(outShare)
		}
		if rep, ok := w.(devicewire.AssistantShareAuthorityReporter); ok {
			rep.SetAssistantShareAuthority(outAssistant)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	resp, err := serveCarrierHTTP(context.Background(), handler, raw)
	if err != nil {
		t.Fatalf("serveCarrierHTTP: %v", err)
	}
	if gotShare != inShare {
		t.Fatalf("request ShareAuthority = %+v, want %+v", gotShare, inShare)
	}
	if gotAssistant != inAssistant {
		t.Fatalf("request AssistantShareAuthority = %+v, want %+v", gotAssistant, inAssistant)
	}
	if resp.ShareAuthority == nil || *resp.ShareAuthority != outShare {
		t.Fatalf("response ShareAuthority = %+v, want %+v", resp.ShareAuthority, outShare)
	}
	if resp.AssistantShareAuthority == nil || *resp.AssistantShareAuthority != outAssistant {
		t.Fatalf("response AssistantShareAuthority = %+v, want %+v", resp.AssistantShareAuthority, outAssistant)
	}
}
