package node

// This file holds the platform-independent contract and redaction guards for the opt-in Mac parity harness
// (imessage_package_darwin_test.go, //go:build darwin). The harness is compiled only for darwin and executed on a
// Mac (the T16271-V2 run), so the properties below are tested on every host, including the Linux CI worker:
//
//   - the two connector.list cases of the T16271-2 reader list keep their exact golden params {} and their mac
//     dimension (list_mac with mac=true, list_not_mac with mac=false);
//   - the mac=false list contract is answered through the node's production imessage port on a non-darwin host,
//     where the built-in dispatch derives mac=false from runtime.GOOS;
//   - the real-home decoder never formats raw connector.list JSON (a real-home answer can carry denial guide
//     lines that name the concrete PERSONA_NODE_PRIVACY_PROGRAM path and other user-specific paths);
//   - the re-executed real-home child's verdict document contains only the status word.
//
// The live darwin harness reproduces list_mac package-vs-built-in over the plugin wire with the exact params {}.
// list_not_mac is the non-Mac deployment shape: neither the shipped darwin package program nor the darwin built-in
// dispatch can emit the empty list over the wire because both derive mac from runtime.GOOS. Its package-side parity
// is covered by TestLocalConnectorsOnlyOnAMac in connector/conformance/imessagetest and the port test below.

import (
	"context"
	"encoding/json"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/imessagewire"
	"github.com/nwverse/persona/server/internal/node/imessageport"
)

// imessageParityListParams is the exact params object the T16271-2 parity writer recorded for both list cases
// (reader/list_mac.json and reader/list_not_mac.json): an empty object. The list branch of the dispatch does not
// read an id, but the harness must send the contract's exact bytes rather than a convenience {"id":"imessage"}.
var imessageParityListParams = json.RawMessage(`{}`)

// imessageParityListCase is one connector.list case of the T16271-2 reader list. The two cases share params {} and
// differ only in the mac argument the parity writer passed to serveLocalConnector (true on a Mac, false on a
// computer that is not a Mac).
type imessageParityListCase struct {
	Name   string
	Params json.RawMessage
	Mac    bool
}

// imessageParityListCases is the canonical list-case inventory the darwin harness's live phase ranges over. Only
// the mac=true case is wire-reachable on a darwin node; see the file comment for how list_not_mac is held.
var imessageParityListCases = []imessageParityListCase{
	{Name: "list_mac", Params: imessageParityListParams, Mac: true},
	{Name: "list_not_mac", Params: imessageParityListParams, Mac: false},
}

// imessageListVerdict is the only data the optional real-home status step carries out of a connector.list answer:
// the single connector row's closed-set status word and, for the in-memory privacy-program assertion only, its
// denial guide lines. The guide is never logged or written to the child verdict file.
type imessageListVerdict struct {
	Status string
	Guide  []string
}

// decodeIMessageListVerdict parses a connector.list answer and returns the one row's status and guide. It is the
// redacting decoder for real-home results: every error it returns contains only structural facts (the decoder's
// own syntax error and the row count), never the raw answer bytes, so a caller cannot accidentally relay denial
// guide lines or user-specific paths through t.Fatalf.
func decodeIMessageListVerdict(raw json.RawMessage) (imessageListVerdict, error) {
	var list struct {
		Connectors []struct {
			Status string   `json:"status"`
			Guide  []string `json:"guide"`
		} `json:"connectors"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return imessageListVerdict{}, err
	}
	if len(list.Connectors) != 1 {
		return imessageListVerdict{}, &imessageListRowCountError{Rows: len(list.Connectors)}
	}
	return imessageListVerdict{Status: list.Connectors[0].Status, Guide: list.Connectors[0].Guide}, nil
}

// imessageListRowCountError reports a structural list-shape problem without echoing the answer.
type imessageListRowCountError struct {
	Rows int
}

func (e *imessageListRowCountError) Error() string {
	return "connector.list returned " + strconv.Itoa(e.Rows) + " connector rows, want exactly 1"
}

// imessageChildVerdictJSON is the exact, minimal document the re-executed real-home child writes to its verdict
// file: only the status word. The guide and any error detail stay in the child process and are never relayed to
// the parent's test output.
func imessageChildVerdictJSON(status string) []byte {
	data, err := json.Marshal(struct {
		Status string `json:"status"`
	}{Status: status})
	if err != nil {
		// The shape is one string field; json.Marshal cannot fail for it.
		panic(err)
	}
	return data
}

// TestIMessageParityListCaseContract locks the T16271-2 list-case contract the Mac harness must reproduce:
// exact params {} for both cases and the mac dimension. It also exercises the mac=false answer through the node's
// production imessage port on a non-darwin host, which is the same seam localConnector uses.
func TestIMessageParityListCaseContract(t *testing.T) {
	if len(imessageParityListCases) != 2 {
		t.Fatalf("list case inventory has %d entries, want list_mac and list_not_mac", len(imessageParityListCases))
	}
	byName := map[string]imessageParityListCase{}
	for _, c := range imessageParityListCases {
		byName[c.Name] = c
		if strings.TrimSpace(string(c.Params)) != "{}" {
			t.Fatalf("%s params = %s, want the exact T16271-2 params {}", c.Name, c.Params)
		}
		var params map[string]any
		if err := json.Unmarshal(c.Params, &params); err != nil {
			t.Fatalf("%s params are not a JSON object: %v", c.Name, err)
		}
		if len(params) != 0 {
			t.Fatalf("%s params must be the empty object {}, got %v", c.Name, params)
		}
	}
	macCase := byName["list_mac"]
	if !macCase.Mac {
		t.Fatal("list_mac must carry mac=true")
	}
	notMacCase := byName["list_not_mac"]
	if notMacCase.Mac {
		t.Fatal("list_not_mac must carry mac=false")
	}

	// Trimmed builds must answer the N-1 request with an empty list even on a Mac.
	if runtime.GOOS == "darwin" && imessageport.Serve(nodeModules()) != nil {
		return // The live Darwin harness covers list_mac.
	}
	res, err := localConnector(context.Background(), imessagewire.MethodList, notMacCase.Params)
	if err != nil {
		t.Fatalf("list_not_mac through the node port: %v", err)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"connectors":[]}` {
		t.Fatalf("list_not_mac answer = %s, want {\"connectors\":[]}", raw)
	}
}

// TestDecodeIMessageListVerdictRedaction holds the privacy fix: the decoder returns the status and guide for
// in-memory use, but every error path omits the raw answer, including denial guide lines and user-specific paths.
func TestDecodeIMessageListVerdictRedaction(t *testing.T) {
	const canary = "REDACTION-CANARY-7Q2X9K"

	// A realistic real-home no_permission answer whose guide names the concrete privacy-program path.
	valid := json.RawMessage(`{"connectors":[{"id":"imessage","status":"no_permission","via":"launchd",` +
		`"guide":["Open System Settings > Privacy & Security > Full Disk Access.",` +
		`"Grant access to ` + canary + ` at /synthetic-redaction-canary/persona-node."]}]}`)
	verdict, err := decodeIMessageListVerdict(valid)
	if err != nil {
		t.Fatalf("decode valid list verdict: %v", err)
	}
	if verdict.Status != string(imessagewire.ReaderStateNoPermission) {
		t.Fatalf("status = %q, want %q", verdict.Status, imessagewire.ReaderStateNoPermission)
	}
	if joined := strings.Join(verdict.Guide, "\n"); !strings.Contains(joined, canary) {
		t.Fatal("the guide must be returned in memory so the harness can assert it names the privacy program")
	}

	// Malformed JSON with the canary embedded: the syntax error must not echo the raw answer.
	malformed := json.RawMessage(`{"connectors":[{"status":"no_permission"}]} ` + canary + ` broken`)
	_, err = decodeIMessageListVerdict(malformed)
	if err == nil {
		t.Fatal("malformed list answer must fail to decode")
	}
	if strings.Contains(err.Error(), canary) {
		t.Fatalf("decoder error leaked raw answer data: %v", err)
	}

	// Wrong row counts with the canary in the raw answer: the structural error reports the count only.
	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"connectors":[],"canary":"` + canary + `"}`),
		json.RawMessage(`{"connectors":[{"status":"ok"},{"status":"ok"}],"canary":"` + canary + `"}`),
	} {
		_, err := decodeIMessageListVerdict(raw)
		if err == nil {
			t.Fatal("a list answer without exactly one row must fail")
		}
		if strings.Contains(err.Error(), canary) {
			t.Fatalf("row-count error leaked raw answer data: %v", err)
		}
	}
}

// TestIMessageChildVerdictJSONStatusOnly holds the child-output fix: the verdict file the parent reads has the
// single status field and no guide or error detail.
func TestIMessageChildVerdictJSONStatusOnly(t *testing.T) {
	raw := imessageChildVerdictJSON(string(imessagewire.ReaderStateNoPermission))
	if string(raw) != `{"status":"no_permission"}` {
		t.Fatalf("child verdict = %s, want exactly {\"status\":\"no_permission\"}", raw)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed) != 1 {
		t.Fatalf("child verdict must contain only status, got %v", parsed)
	}
}
