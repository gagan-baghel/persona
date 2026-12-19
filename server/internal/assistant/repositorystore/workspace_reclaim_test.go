package repositorystore

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

func TestWorkspaceMergeProofRequiresCurrentDeliveryBinding(t *testing.T) {
	st := backendDB(t)
	ctx := t.Context()
	const todo, op = "backend", "op_delivery"
	set, err := st.TodoRepositories(ctx, todo)
	if err != nil {
		t.Fatal(err)
	}
	identity := set.Repositories[0].SourceSnapshot.Identity
	links := repositorywire.LinksInput{ExpectedRevision: &set.Revision}
	for number, role := range map[string]string{"1": "delivery", "2": "reference", "3": "delivery"} {
		links.Links = append(links.Links, repositorywire.LinkInput{URL: identity.CanonicalURL + "/pull/" + number, Role: role})
	}
	if _, err := st.SetTodoRepositoryLinks(ctx, todo, "web", links); err != nil {
		t.Fatal(err)
	}
	backendPlan(t, st, op, nil)
	r, err := st.BeginTaskWorkspace(ctx, todo, op, "assistant")
	if err != nil {
		t.Fatal(err)
	}
	// The delivery evidence survives even if preparation was interrupted.
	r.State = "failed"
	if r, err = st.SaveTaskWorkspaceResult(ctx, todo, op, r.Revision, *r); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	proof := taskworkspace.MergeProof{Repository: identity, PRURL: identity.CanonicalURL + "/pull/1",
		HeadOID: repositorywire.CommitOID(strings.Repeat("1", 40)), ResultOID: repositorywire.CommitOID(strings.Repeat("2", 40)), MergedAt: now.Add(-time.Minute)}
	reference, short, wrong := proof, proof, proof
	reference.PRURL = identity.CanonicalURL + "/pull/2"
	short.HeadOID = short.HeadOID[:7]
	wrong.Repository.Path = "example/other"
	for _, p := range []taskworkspace.MergeProof{reference, short, wrong} {
		if changed, err := st.SaveWorkspaceDeliveryMerge(ctx, "assistant", todo, p); changed || err != nil {
			t.Fatalf("accepted inadequate proof %+v: %v %v", p, changed, err)
		}
	}
	if changed, err := st.SaveWorkspaceDeliveryMerge(ctx, "assistant", todo, proof); !changed || err != nil {
		t.Fatalf("record delivery: %v %v", changed, err)
	}
	setting := taskworkspace.RetentionSetting{Since: now.Add(-time.Hour), Override: "immediate"}
	if err := st.PutSetting(ctx, taskworkspace.RetentionSettingKey, setting); err != nil {
		t.Fatal(err)
	}
	window := taskworkspace.ReclaimWindow{Setting: setting, Cutoff: now}
	if rows, err := st.ReclaimCandidates(ctx, "assistant", window); len(rows) != 0 || err != nil {
		t.Fatalf("a delivery merge made an open task eligible: %+v %v", rows, err)
	}
	if _, err := st.UpdateTodo(ctx, todo, nil, nil, new(true), now); err != nil {
		t.Fatal(err)
	}
	candidate := func() taskworkspace.ReclaimCandidate {
		t.Helper()
		rows, err := st.ReclaimCandidates(ctx, "assistant", window)
		if err != nil || len(rows) != 1 {
			t.Fatalf("closed candidates: %+v %v", rows, err)
		}
		return rows[0]
	}
	wantProbe := []string{identity.CanonicalURL + "/pull/3"}
	if urls, err := st.TakeWorkspaceMergeProbes(ctx, candidate()); err != nil || !slices.Equal(urls, wantProbe) {
		t.Fatalf("targeted lookups: %v %v", urls, err)
	}
	if urls, err := st.TakeWorkspaceMergeProbes(ctx, candidate()); err != nil || len(urls) != 0 {
		t.Fatalf("repeated targeted lookups: %v %v", urls, err)
	}
	claim := func(want ...taskworkspace.MergeProof) {
		t.Helper()
		claimed, got, err := st.ClaimWorkspaceReclaim(ctx, candidate(), window)
		if err != nil || !slices.EqualFunc(want, got, func(a, b taskworkspace.MergeProof) bool {
			return a.HeadOID == b.HeadOID && a.ResultOID == b.ResultOID && a.Repository == b.Repository &&
				a.PRURL == b.PRURL && a.MergedAt.Equal(b.MergedAt)
		}) {
			t.Fatalf("claim evidence: %+v %v, want %+v", got, err, want)
		}
		reply := *claimed
		reply.NodeOperationID, reply.ReclaimAttempt = op, claimed.ReclaimClaim.Attempt
		reply.Error = taskworkspace.Failure("worktree_dirty", "reclaim", op, "web", "")
		if err := st.SaveWorkspaceReclaim(ctx, candidate(), reply); err != nil {
			t.Fatal(err)
		}
	}
	claim(proof)
	if _, err := st.SetTodoRepositoryLinkRole(ctx, todo, proof.PRURL, "reference"); err != nil {
		t.Fatal(err)
	}
	claim()
	if _, err := st.SetTodoRepositoryLinkRole(ctx, todo, proof.PRURL, "delivery"); err != nil {
		t.Fatal(err)
	}
	conflict := proof
	conflict.HeadOID = repositorywire.CommitOID(strings.Repeat("3", 40))
	if changed, err := st.SaveWorkspaceDeliveryMerge(ctx, "assistant", todo, conflict); err != nil || !changed {
		t.Fatalf("record conflict: %v %v", changed, err)
	}
	claim()
	if saved, _ := candidate().Snapshot(); len(saved.DeliveryMerges) != 2 || saved.DeliveryMerges[0].HeadOID != proof.HeadOID || saved.ReclaimError == nil || saved.ReclaimError.Code != "worktree_dirty" {
		t.Fatalf("merge history or refusal lost: %+v", saved)
	}
}
