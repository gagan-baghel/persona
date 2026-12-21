package repository

import (
	"context"
	"fmt"
	"strings"
)

// BuildDeliveryReleaseKeys reads every delivery link once and returns the
// canonical URLs the host confirms as closed-terminal while at least one
// delivery PR of the same task is merged. A caller-supplied claim never
// authorizes anything; every key here comes from a live remote read. Any read
// failure fails closed: the affected target gets no key, so a transient host
// error can never authorize a demotion.
func BuildDeliveryReleaseKeys(ctx context.Context, links []TaskLink, read func(context.Context, string) (ReviewStatus, error)) map[string]bool {
	states := map[string]ReviewStatus{}
	var mergedSibling bool
	for _, link := range links {
		role, _ := NormalizeLinkRole(link.Role)
		if role != LinkRoleDelivery || (link.Kind != "pull_request" && link.Kind != "issue") {
			continue
		}
		status, err := read(ctx, link.CanonicalURL)
		if err != nil {
			continue
		}
		states[link.CanonicalURL] = status
		// Compare case-insensitively: built-in GitHub/GitLab normalize to the
		// lowercase constants, but a provider Describe answer may carry another
		// casing. Semantic equality still excludes open and merged targets.
		if link.Kind == "pull_request" && strings.EqualFold(status.State, ReviewMerged) {
			mergedSibling = true
		}
	}
	keys := map[string]bool{}
	for _, link := range links {
		role, _ := NormalizeLinkRole(link.Role)
		if role != LinkRoleDelivery || (link.Kind != "pull_request" && link.Kind != "issue") {
			continue
		}
		status, ok := states[link.CanonicalURL]
		if !ok || !mergedSibling {
			continue
		}
		if strings.EqualFold(status.State, ReviewClosed) {
			keys[link.CanonicalURL] = true
		}
	}
	return keys
}

// PreserveDeliveryWithProof is PreserveDelivery with one narrow exception: a
// delivery obligation whose canonical URL is in the live releaseKeys may be
// reclassified or removed (a closed unmerged redundant PR/issue beside a merged
// delivery sibling). Every other change keeps the owner-only refusal.
func PreserveDeliveryWithProof(before, after []TaskRepository, releaseKeys map[string]bool) error {
	obligations := deliveryObligations(before)
	retained := deliveryObligations(after)
	for url, kind := range obligations {
		if retained[url] == kind || releaseKeys[url] {
			continue
		}
		return fmt.Errorf("only the owner can remove or reclassify an existing delivery: %s; keep the link or ask the owner to change it", url)
	}
	return nil
}

func deliveryObligations(rows []TaskRepository) map[string]string {
	links := make(map[string]string)
	for _, row := range rows {
		for _, link := range row.Links {
			role, _ := NormalizeLinkRole(link.Role)
			if role == LinkRoleDelivery && (link.Kind == "pull_request" || link.Kind == "issue") {
				links[link.CanonicalURL] = link.Kind
			}
		}
	}
	return links
}
