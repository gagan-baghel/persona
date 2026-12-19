//go:build !assistant_shard || assistant_tools_prompts

package assistant

import (
	"context"
	"errors"
	"html"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

func codeHostReviewService(t *testing.T, p *mergeRequestProvider, pr string) (*Service, Todo) {
	t.Helper()
	s, _, todo := newSupervisedService(t)
	s.deploy.forge = &fakeForge{} // GitHub must not be asked about another host
	if p != nil {
		s.repoExt = p
	}
	setDeliveryGate(t, s, deliveryGateMerged)
	s.setTaskStage(context.Background(), todo.ID, "review", pr)
	if got := todoNow(s, todo.ID); got.PRURL != pr {
		t.Fatalf("delivery not recorded: %q", got.PRURL)
	}
	return s, todo
}

func TestAcceptedReadsOtherCodeHosts(t *testing.T) {
	for _, tc := range []struct {
		name      string
		provider  bool
		state     string
		off       bool
		fail      error
		pr        string
		refuse    string
		live      bool
		unchecked bool
	}{
		{name: "open on a provider", provider: true, state: "open", pr: acmeMR, refuse: "not merged"},
		{name: "closed on a provider", provider: true, state: "closed", pr: acmeMR, refuse: "not merged"},
		{name: "merged on a provider", provider: true, state: "merged", pr: acmeMR},
		{name: "provider merge satisfies inherited live", provider: true, state: "merged", pr: acmeMR, live: true},
		{name: "provider without states", provider: true, pr: acmeMR, unchecked: true},
		{name: "provider times out", provider: true, pr: acmeMR, fail: context.DeadlineExceeded, refuse: "交付状态暂时无法验证"},
		{name: "provider off", provider: true, state: "open", off: true, pr: acmeMR, refuse: "provider_off"},
		{name: "provider fails", provider: true, state: "open", fail: &repository.ProviderError{Code: "not_signed_in", Provider: "Acme Code"}, pr: acmeMR, refuse: "not_signed_in"},
		{name: "host no one reads", pr: "https://git.example.test/team/app/merge_requests/3", live: true, unchecked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p *mergeRequestProvider
			if tc.provider {
				p = &mergeRequestProvider{acmeProvider: newAcmeProvider(), state: tc.state, describeErr: tc.fail}
			}
			s, todo := codeHostReviewService(t, p, tc.pr)
			if tc.live {
				setDeliveryGate(t, s, deliveryGateLive)
			}
			if tc.off {
				p.set(true, repository.ProviderOff)
			}
			res, err := acceptReview(s, todo.ID, nil)
			got := todoNow(s, todo.ID)
			if tc.refuse != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refuse) || !strings.Contains(err.Error(), tc.pr) {
					t.Fatalf("accepted (%v): %s", err, res)
				}
				if got.DoneAt != nil {
					t.Fatalf("closed at %v", got.DoneAt)
				}
				return
			}
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if got.DoneAt == nil {
				t.Fatalf("not closed: %s", res)
			}
			if tc.unchecked {
				r := triageLatestReview(got.Supervision)
				if r == nil || r.Verdict != reviewAccepted || r.DeliveryVerification == nil ||
					!slices.ContainsFunc(r.DeliveryVerification.Checks, func(c assistantwire.DeliveryCheck) bool {
						return c.Kind == assistantwire.DeliveryCheckPR && c.URL == tc.pr &&
							c.Status == assistantwire.DeliveryUnverified && c.Reason == repository.PRFollowupReasonHostNotConnected
					}) {
					t.Fatalf("acceptance did not record the unchecked MR: %+v", r)
				}
				const notice = "未核验，以主管提供的证据为准"
				card := s.conclusionCard(t.Context(), got, acceptAsk{Conclusion: true}).JSON()
				if !strings.Contains(res, notice) || !strings.Contains(card, notice) || !strings.Contains(html.UnescapeString(card), tc.pr) {
					t.Fatalf("unchecked MR missing from the reply or card: %s; %s", res, card)
				}
			}
		})
	}
}

func TestUnsupportedDeliveryStillChecksGitHubPR(t *testing.T) {
	const mr = "https://git.example.test/team/app/merge_requests/3"
	for _, tc := range []struct {
		name   string
		forge  *fakeForge
		refuse string
	}{
		{name: "merged", forge: &fakeForge{merged: true, sha: mergeSHA}},
		{name: "open", forge: &fakeForge{}, refuse: "not merged"},
		{name: "timeout", forge: &fakeForge{err: context.DeadlineExceeded}, refuse: "交付状态暂时无法验证"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, todo := codeHostReviewService(t, nil, mr)
			s.deploy.forge = tc.forge
			s.setTaskStage(t.Context(), todo.ID, "review", "https://github.com/o/r/pull/9")
			// Make the unsupported MR primary so the gate encounters it before GitHub.
			s.setTaskStage(t.Context(), todo.ID, "review", mr)
			res, err := acceptReview(s, todo.ID, nil)
			if tc.refuse == "" {
				if err != nil || todoNow(s, todo.ID).DoneAt == nil {
					t.Fatalf("merged GitHub PR and unchecked MR did not pass: %v; %s", err, res)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.refuse) || todoNow(s, todo.ID).DoneAt != nil {
				t.Fatalf("GitHub gate result: %v; %s, want %q", err, res, tc.refuse)
			}
		})
	}
}

// The review's own link may name the other host's request, as it may a GitHub PR.
func TestAcceptedLinkNamesOtherHostRequest(t *testing.T) {
	p := &mergeRequestProvider{acmeProvider: newAcmeProvider(), state: "open"}
	s, todo := codeHostReviewService(t, p, acmeMR)
	if _, err := acceptReview(s, todo.ID, map[string]any{"link": acmeMR}); err == nil || !strings.Contains(err.Error(), "not merged") {
		t.Fatalf("an open request named by the review's link was accepted: %v", err)
	}
}

// codeHostFor routes by host: GitHub pull requests and gitlab.com to the built-ins, claimed hosts to their provider, the
// rest to none.
func TestCodeHostRouting(t *testing.T) {
	s := withKnowledge(&Service{})
	s.deploy.forge = &fakeForge{}
	s.repoExt = &mergeRequestProvider{acmeProvider: newAcmeProvider()}
	for url, want := range map[string]string{
		"https://github.com/o/r/pull/9": "GitHub",
		acmeMR:                          "Acme Code",
		"https://gitlab.com/g/r/-/merge_requests/1":         "GitLab",
		"https://github.com/o/r/issues/9":                   "",
		"https://elsewhere.example.test/g/r/merge_requests": "",
	} {
		h, _ := s.codeHostFor(t.Context(), url)
		name := ""
		if h != nil {
			name = h.Name()
		}
		if name != want {
			t.Errorf("%s: %q, want %q", url, name, want)
		}
	}
}

// #11584: a provider declaring pr_status is read with repo.pr_status, not repo.describe.
func TestAcceptedReadsProviderPRStatus(t *testing.T) {
	for _, tc := range []struct{ describe, prState, refuse string }{
		{describe: "open", prState: "merged"},
		{describe: "merged", prState: "open", refuse: "not merged"},
	} {
		p := &prStatusProvider{mergeRequestProvider: &mergeRequestProvider{acmeProvider: newAcmeProvider(), state: tc.describe}, prState: tc.prState}
		s, todo := codeHostReviewService(t, nil, acmeMR)
		s.repoExt = p
		p.asked()
		_, err := acceptReview(s, todo.ID, nil)
		if tc.refuse == "" && err != nil || tc.refuse != "" && (err == nil || !strings.Contains(err.Error(), tc.refuse)) {
			t.Fatalf("pr_status %s, describe %s: %v", tc.prState, tc.describe, err)
		}
		if asked := p.asked(); !slices.Contains(asked, "pr_status") || slices.Contains(asked, "describe") {
			t.Fatalf("asked %v", asked)
		}
	}
}

func TestAcceptedReadsNodeAdapterDelivery(t *testing.T) {
	for _, tc := range []struct {
		name         string
		link, detail repositorywire.AdapterLinkState
		blocked      bool
	}{
		{name: "current detail is open", link: repositorywire.AdapterLinkMerged, detail: repositorywire.AdapterLinkOpen, blocked: true},
		{name: "current detail is merged", link: repositorywire.AdapterLinkOpen, detail: repositorywire.AdapterLinkMerged},
		{name: "fallback is open", link: repositorywire.AdapterLinkOpen, blocked: true},
		{name: "fallback is merged", link: repositorywire.AdapterLinkMerged},
		{name: "adapter cannot read the state"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _, todo := newLinkedDeliveryTask(t, repository.TaskLink{
				Kind: "pull_request", CanonicalURL: adapterTaskLink, Role: repository.LinkRoleDelivery, Provenance: repository.LinkProvenanceExplicit,
			})
			setDeliveryGate(t, s, deliveryGateMerged)
			s.deploy.forge = &fakeForge{}
			todosTold(t, s) // Drain the fixture's pending publication before replacing its devices.
			d := reviewAdapterDevices(s, tc.link, tc.detail)

			reply, err := acceptReview(s, todo.ID, map[string]any{
				"note":   "Review the delivery.",
				"checks": []ReviewCheck{{Criterion: "The fix is merged and running.", Met: true, Evidence: "Checked the review."}},
			})
			if tc.blocked {
				if err == nil || !strings.Contains(err.Error(), adapterTaskLink) || todoNow(s, todo.ID).DoneAt != nil {
					t.Fatalf("accept = %q, %v", reply, err)
				}
			} else if err != nil || todoNow(s, todo.ID).DoneAt == nil {
				t.Fatalf("accept = %q, %v", reply, err)
			}
			wantOps := []repositorywire.AdapterOp{repositorywire.AdapterOpRepoGet, repositorywire.AdapterOpLinkResolve}
			if tc.detail != "" {
				wantOps = append(wantOps, repositorywire.AdapterOpPRGet)
			}
			checkReviewAdapterCalls(t, d.takeCalls(), wantOps...)
		})
	}
}

func TestCodeHostReadsNodeReviewFromCapableComputer(t *testing.T) {
	s := &Service{}
	d := reviewAdapterDevices(s, repositorywire.AdapterLinkOpen, repositorywire.AdapterLinkMerged)
	d.set("computer-b", d.nodes["computer-a"])
	primary := exampleAdapterNode(adapterHost)
	primary.reply = func(req repositorywire.AdapterCallRequest) (repositorywire.AdapterCallResponse, error) {
		if req.Op == repositorywire.AdapterOpLinkResolve {
			return repositorywire.AdapterCallResponse{}, apierr.ErrOffline
		}
		return exampleAdapterReply(req)
	}
	d.set("computer-a", primary)

	h, host := s.codeHostFor(t.Context(), adapterTaskLink)
	if h == nil || host != adapterHost {
		t.Fatalf("review host = %v (%q)", h, host)
	}
	status, err := h.ReviewStatus(t.Context(), adapterTaskLink)
	if err != nil || !status.Merged() || status.MergeCommit != "fedcba9876543210fedcba9876543210fedcba98" ||
		status.UpdatedAt.Format("15:04:05Z07:00") != "06:30:00Z" || status.TerminalAt.Format("15:04:05Z07:00") != "06:29:00Z" {
		t.Fatalf("review status = %+v, %v", status, err)
	}
	proof := status.MergeProof
	if proof == nil || !proof.Valid() || proof.Repository.Provider != adapterProvider || proof.PRURL != adapterTaskLink ||
		proof.HeadOID != "0123456789abcdef0123456789abcdef01234567" || string(proof.ResultOID) != status.MergeCommit || !proof.MergedAt.Equal(status.TerminalAt) {
		t.Fatalf("workspace proof from pr.get: %+v", proof)
	}
	calls := d.takeCalls()
	checkReviewAdapterCalls(t, calls, repositorywire.AdapterOpRepoGet, repositorywire.AdapterOpLinkResolve, repositorywire.AdapterOpLinkResolve, repositorywire.AdapterOpPRGet)
	if last := calls[len(calls)-1]; last.machine != "computer-b" {
		t.Fatalf("pr.get was sent to %s", last.machine)
	}
}

func TestCodeHostNodeAdapterRejectsIssueAsReview(t *testing.T) {
	s := &Service{}
	const issueURL = adapterRepo + "/issues/7"
	d := reviewAdapterDevices(s, repositorywire.AdapterLinkOpen, repositorywire.AdapterLinkMerged)
	node := d.nodes["computer-a"]
	node.reply = func(req repositorywire.AdapterCallRequest) (repositorywire.AdapterCallResponse, error) {
		if req.Op == repositorywire.AdapterOpLinkResolve {
			return adapterSuccess(repositorywire.AdapterLinkResolveResult{Kind: repositorywire.AdapterLinkIssue, Number: "7", CanonicalURL: issueURL, State: repositorywire.AdapterLinkOpen})
		}
		return exampleAdapterReply(req)
	}
	d.set("computer-a", node)
	h, _ := s.codeHostFor(t.Context(), issueURL)
	if h == nil {
		t.Fatal("Node adapter was not selected")
	}
	if _, err := h.ReviewStatus(t.Context(), issueURL); !errors.Is(err, errNotReviewRequest) {
		t.Fatalf("review read of an issue = %v", err)
	}
	checkReviewAdapterCalls(t, d.takeCalls(), repositorywire.AdapterOpRepoGet, repositorywire.AdapterOpLinkResolve)
}
