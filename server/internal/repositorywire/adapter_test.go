package repositorywire

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNodeAdapterProvider(t *testing.T) {
	provider := NodeAdapterProvider("acme-code")
	if id, ok := SplitNodeAdapterProvider(provider); id != "acme-code" || !ok || !IsCustomProvider(provider) {
		t.Fatalf("cannot round-trip %q: %q, %v", provider, id, ok)
	}
	for _, value := range []string{"node:", "node:Acme", "node:-acme", "node:acme/tool", "node:" + strings.Repeat("a", 33)} {
		if IsNodeAdapterProvider(value) || IsCustomProvider(value) {
			t.Errorf("accepted malformed provider %q", value)
		}
	}
	if !IsCustomProvider("ext:acme/code") || IsNodeAdapterProvider("ext:acme/code") || IsCustomProvider("github") {
		t.Fatal("custom providers must recognize extension IDs, while built-ins keep their own identity")
	}
}

func TestAdapterOperationCapabilities(t *testing.T) {
	tests := map[AdapterCapability][]AdapterOp{
		"":                        {"repo.get", "link.resolve"},
		AdapterCapabilityPRStatus: {"pr.get"},
		AdapterCapabilityPRRead:   {"pr.list", "pr.comments"},
		AdapterCapabilityBranches: {"branch.list", "branch.get"},
		AdapterCapabilityCommits:  {"commit.list", "commit.get"},
		AdapterCapabilityIssues:   {"issue.list", "issue.get", "issue.comments"},
		AdapterCapabilityFiles:    {"tree.list", "file.get"},
		AdapterCapabilityWorktree: {"worktree.prepare"},
	}
	var all []AdapterCapability
	for cap, ops := range tests {
		if cap != "" {
			if !cap.Valid() {
				t.Errorf("capability %q cannot be configured", cap)
			}
			all = append(all, cap)
		}
		for _, op := range ops {
			if (AdapterInfo{}).Allows(op) != (cap == "") {
				t.Errorf("incorrect default access for %q", op)
			}
			for declared := range tests {
				info := AdapterInfo{Capabilities: []AdapterCapability{declared}}
				if info.Allows(op) != (cap == "" || cap == declared) {
					t.Errorf("operation %q under capability %q", op, declared)
				}
			}
		}
	}
	info := AdapterInfo{Capabilities: all}
	if info.Allows("pr.merge") || AdapterCapability("").Valid() || AdapterCapability("pr_write").Valid() {
		t.Fatal("accepted an undeclared operation or capability")
	}
}

func TestCheckAdapterRepoGetAnswer(t *testing.T) {
	info := AdapterInfo{ID: "acme-code", Hosts: []string{"code.example.com"}}
	request := AdapterCallRequest{Op: AdapterOpRepoGet}
	raw := AdapterPayload(`{
		"instance_url":"https://code.example.com","path":"team/app","canonical_url":"https://code.example.com/team/app",
		"clone_url":"ssh://git@code.example.com/team/app.git","display_name":"Team\nApp","unknown":"extra"
	}`)
	result, err := CheckAdapterData(info, request, raw)
	if err != nil {
		t.Fatal(err)
	}
	var parsed AdapterRepoGetResult
	if err := json.Unmarshal(result, &parsed); err != nil || parsed.DisplayName != "Team App" || parsed.CloneURL == "" ||
		strings.Contains(string(result), "unknown") {
		t.Fatalf("unexpected result %s (%v)", result, err)
	}
	for _, bad := range []string{
		strings.Replace(string(raw), "git@code.example.com", "git@other.example.com", 1),
		strings.ReplaceAll(string(raw), "code.example.com", "other.example.com"),
		`{"instance_url":"https://code.example.com","path":"team/app","canonical_url":"https://code.example.com/other/app"}`,
		`null`, `[]`,
	} {
		if _, err := CheckAdapterData(info, request, AdapterPayload(bad)); err == nil {
			t.Errorf("accepted malformed repo.get data %s", bad)
		}
	}
}

func TestCheckAdapterLinkAnswer(t *testing.T) {
	info := AdapterInfo{ID: "acme-code", Hosts: []string{"code.example.com"}}
	params := AdapterPayload(`{
		"repo":{"instance_url":"https://code.example.com","path":"team/app","canonical_url":"https://code.example.com/team/app"},
		"kind":"issue","number":"12"
	}`)
	request := AdapterCallRequest{Op: AdapterOpLinkResolve, Params: params}
	valid := `{"kind":"issue","number":"12","canonical_url":"https://code.example.com/team/app/issues/12","title":"Example issue"}`
	if _, err := CheckAdapterData(info, request, AdapterPayload(valid)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(valid, "team/app", "another/app", 1), valid[:len(valid)-1] + `,"state":"unknown"}`,
		strings.Replace(valid, `"number":"12"`, `"number":"13"`, 1), strings.Replace(valid, `"issue"`, `"tag"`, 1),
	} {
		if _, err := CheckAdapterData(info, request, AdapterPayload(bad)); err == nil {
			t.Errorf("accepted malformed link.resolve data %s", bad)
		}
	}
	request.Params = AdapterPayload(strings.Replace(string(params), `"kind":"issue"`, `"kind":"tag"`, 1))
	if _, err := CheckAdapterData(info, request, AdapterPayload(valid)); err == nil {
		t.Fatal("accepted an invalid requested link kind")
	}
}

func TestCheckAdapterPRCommentsBoundsText(t *testing.T) {
	raw, err := json.Marshal(AdapterPRCommentsResult{Items: []AdapterPRComment{
		{ID: "1", Kind: AdapterCommentKindReviewInline, Body: strings.Repeat("€", 2048), CreatedAt: "2026-12-04T09:30:00+03:00"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := CheckAdapterData(AdapterInfo{}, AdapterCallRequest{Op: AdapterOpPRComments}, raw)
	if err != nil {
		t.Fatal(err)
	}
	var parsed AdapterPRCommentsResult
	if err := json.Unmarshal(result, &parsed); err != nil || len(parsed.Items) != 1 {
		t.Fatalf("unexpected result (%v)", err)
	}
	item := parsed.Items[0]
	if !item.Truncated || len(item.Body) > 2048 || !utf8.ValidString(item.Body) || item.CreatedAt != "2026-12-04T06:30:00Z" {
		t.Errorf("bad comment bounds: truncated=%v bytes=%d created_at=%q", item.Truncated, len(item.Body), item.CreatedAt)
	}
}

func TestCheckAdapterPRCommentResolution(t *testing.T) {
	request := AdapterCallRequest{Op: AdapterOpPRComments}
	for _, tc := range []struct {
		name  string
		field string
		valid bool
	}{
		{"unspecified", "", true},
		{"resolved", `,"resolved":"resolved"`, true},
		{"unresolved", `,"resolved":"unresolved"`, true},
		{"unknown value", `,"resolved":"other"`, false},
		{"boolean", `,"resolved":false`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := AdapterPayload(`{"items":[{"id":"1","kind":"review_inline","body":"Example"` + tc.field + `}]}`)
			result, err := CheckAdapterData(AdapterInfo{}, request, raw)
			if tc.valid {
				if err != nil || !strings.Contains(string(result), tc.field) ||
					(tc.field == "" && strings.Contains(string(result), `"resolved"`)) {
					t.Fatalf("unexpected result %s (%v)", result, err)
				}
			} else if err == nil {
				t.Fatalf("accepted invalid comment resolution %s", tc.field)
			}
		})
	}
	bad := AdapterPayload(`{"items":[{"id":"1","kind":"other","body":"Example","resolved":"unresolved"}]}`)
	if _, err := CheckAdapterData(AdapterInfo{}, request, bad); err == nil {
		t.Fatal("accepted an invalid comment kind")
	}
}

func TestCheckAdapterPRGetAnswer(t *testing.T) {
	const root = "https://code.example.com/team/app"
	params, err := json.Marshal(AdapterPRGetParams{
		Repo:    Identity{InstanceURL: "https://code.example.com", Path: "team/app", CanonicalURL: root},
		HeadRef: "fix/worker-timeout",
	})
	if err != nil {
		t.Fatal(err)
	}
	info := AdapterInfo{ID: "acme-code", Hosts: []string{"code.example.com"}}
	request := AdapterCallRequest{Op: AdapterOpPRGet, Params: params}
	answer := AdapterPRGetResult{
		Number: "7", CanonicalURL: root + "/merge_requests/7", State: AdapterLinkOpen, HeadRef: "fix/worker-timeout",
		Body: strings.Repeat("€", 4096), ReviewState: AdapterReviewApproved, CIState: AdapterCIPending,
		CIChecks: []AdapterCICheck{{Name: "unit-test", Status: AdapterCICheckSkipped}},
	}
	raw, err := json.Marshal(answer)
	if err != nil {
		t.Fatal(err)
	}
	result, err := CheckAdapterData(info, request, raw)
	if err != nil {
		t.Fatal(err)
	}
	var parsed AdapterPRGetResult
	if err := json.Unmarshal(result, &parsed); err != nil || !parsed.Truncated ||
		len(parsed.Body) > 4096 || !utf8.ValidString(parsed.Body) {
		t.Fatalf("bad pull request bounds: truncated=%v bytes=%d (%v)", parsed.Truncated, len(parsed.Body), err)
	}
	if parsed.ReviewState != AdapterReviewApproved || parsed.CIState != AdapterCIPending ||
		len(parsed.CIChecks) != 1 || parsed.CIChecks[0].Status != AdapterCICheckSkipped {
		t.Fatalf("unexpected review %q, CI %q or checks %+v", parsed.ReviewState, parsed.CIState, parsed.CIChecks)
	}
	for _, tc := range []struct {
		name, valid, invalid string
	}{
		{"wrong branch", `"head_ref":"fix/worker-timeout"`, `"head_ref":"fix/other"`},
		{"unknown PR state", `"state":"open"`, `"state":"unknown"`},
		{"unknown review state", `"review_state":"approved"`, `"review_state":"unknown"`},
		{"unknown CI state", `"ci_state":"pending"`, `"ci_state":"unknown"`},
		{"unknown check status", `"status":"skipped"`, `"status":"unknown"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := strings.Replace(string(raw), tc.valid, tc.invalid, 1)
			if _, err := CheckAdapterData(info, request, AdapterPayload(bad)); err == nil {
				t.Fatalf("accepted %s", tc.invalid)
			}
		})
	}
}

func TestAdapterCallResponseKeepsRawJSONData(t *testing.T) {
	const payload = `{"items":[{"id":"1"}]}`
	const wire = `{"ok":true,"data":` + payload + `}`
	var response AdapterCallResponse
	if err := json.Unmarshal([]byte(wire), &response); err != nil || !response.OK || string(response.Data) != payload {
		t.Fatalf("unexpected data %s (%v)", response.Data, err)
	}
	encoded, err := json.Marshal(response)
	if err != nil || string(encoded) != wire {
		t.Fatalf("encoded response %s (%v), want %s", encoded, err, wire)
	}
}
