package assistant

import (
	"context"
	"github.com/nwverse/persona/server/internal/assistant/deliveryverify"
	"github.com/nwverse/persona/server/internal/assistant/gitlabhost"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"strconv"
)

// Code hosts (#11584) are where a task's review requests live. The link's host picks one (codeHostFor): built-in
// GitHub for github.com pull requests, otherwise the Node adapter or extension that claims the host, then
// built-in GitLab (internal/assistant/gitlabhost). A code host has three layers, kept apart:
//
//   - read: ReviewStatus, what the delivery gate asks (supervise_review_delivery.go). GitHub's deploy check
//     (deploy_check.go, prForge.Contains) stays GitHub's own.
//   - events: none are pushed; the minute status sweep (pr_status.go) polls.
//   - writes (comments, reviews, creating and merging requests) are connector tools behind the write gate and the
//     node's git.pr, never a code host's.

type codeHost = deliveryverify.PRHost

var (
	errReviewUnsupported     = repository.ErrReviewUnsupported
	errNotReviewRequest      = repository.ErrNotReviewRequest
	errGitLabTokenUnreadable = gitlabhost.ErrTokenUnreadable
)

func (h managedWorkspaceHost) ObserveWorkspaceMerge(ctx context.Context, todo, url string) {
	s := h.s
	forge, github := s.forge().(prStatusForge)
	if observed := s.observeFollowupPR(ctx, url, forge, github); observed.outcome == followupObserved {
		observed.status.URL = url
		s.observeWorkspaceMerge(ctx, todo, observed.status)
	}
}

// codeHostFor finds the review reader for a URL. Node adapters can identify review links with host-specific paths.
func (s *Service) codeHostFor(ctx context.Context, url string) (codeHost, string) {
	if ciPRURL.MatchString(url) {
		return githubHost{forge: s.forge()}, "github.com"
	}
	host, ok := repository.RemoteHost(url)
	if !ok {
		return nil, ""
	}
	registry := s.repositoryRegistry()
	call, cancel := providerCall(ctx)
	defer cancel()
	if info, ok, _ := registry.Provider(call, url, ""); ok {
		return providerHost{registry: registry, info: info}, host
	}
	if h, ok := gitlabhost.For(host, s.repositoryConfig, func() gitlabhost.ReviewFunc { return s.gitlabReview }); ok {
		return h, host
	}
	return nil, host
}

// otherReviewCandidate also admits plain web links so a Node adapter can confirm their kind.
func otherReviewCandidate(url string) bool {
	return repository.OtherReviewLink(url) || repository.CheckLinkInput(repository.LinkInput{URL: url}) == nil
}

// githubHost is built-in GitHub: the deploy check's forge, read the way it always was (one merge read per check).
type githubHost struct{ forge prForge }

func (githubHost) Name() string { return "GitHub" }

func (g githubHost) ReviewStatus(ctx context.Context, url string) (repository.ReviewStatus, error) {
	m := ciPRURL.FindStringSubmatch(url)
	if m == nil {
		return repository.ReviewStatus{}, errNotReviewRequest
	}
	number, err := strconv.Atoi(m[2])
	if err != nil {
		return repository.ReviewStatus{}, errNotReviewRequest
	}
	if gh, ok := g.forge.(githubForge); ok {
		return deliveryverify.ReadGitHubReviewStatus(ctx, gh.get, m[1], number)
	}
	if statusForge, ok := g.forge.(prStatusForge); ok {
		st, err := statusForge.PRStatus(ctx, m[1], number)
		if err != nil {
			return repository.ReviewStatus{}, err
		}
		out := repository.ReviewStatus{State: st.State, Title: st.Title, Draft: st.Draft, HeadSHA: st.HeadOID,
			TerminalAt: st.terminalAt, MergeProof: st.mergeProof}
		if st.mergeProof != nil {
			out.MergeCommit = string(st.mergeProof.ResultOID)
		}
		return out, nil
	}
	merged, sha, err := g.forge.PRMerge(ctx, m[1], number)
	if err != nil {
		return repository.ReviewStatus{}, err
	}
	if !merged {
		return repository.ReviewStatus{}, errReviewUnsupported
	}
	return repository.ReviewStatus{State: repository.ReviewMerged, MergeCommit: sha}, nil
}

// providerHost finds the repository and the review link, then reads its state within one provider budget.
type providerHost struct {
	registry repository.Registry
	info     repository.ProviderInfo
}

func (p providerHost) Name() string { return p.info.Name }

func (p providerHost) ReviewStatus(ctx context.Context, url string) (repository.ReviewStatus, error) {
	call, cancel := providerCall(withProviderBudget(ctx))
	defer cancel()
	return p.registry.ProviderReviewStatus(call, p.info, url)
}
