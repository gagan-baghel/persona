package assistant

import (
	"context"
	"github.com/nwverse/persona/server/internal/assistant/dispatchmatch"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/codereview"
	"github.com/nwverse/persona/server/internal/assistant/managedworkspace"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

const (
	// Bounds for discovering Git repositories under a non-git task directory.
	maxReviewDiscoverDirs      = 24
	reviewDiscoverConcurrency  = 4
	reviewDiscoverListTimeout  = 10 * time.Second
	reviewDiscoverProbeTimeout = 15 * time.Second
)

// reviewDiscoverTimeout bounds the full non-git repository discovery phase (var for tests).
var reviewDiscoverTimeout = 45 * time.Second

type reviewRepoCandidate struct {
	path        string
	realPath    string
	bound       bool
	aliasMatch  bool
	underParent bool
}

type probedReviewRepo struct {
	root       string
	rev        *proto.GitReview
	scope      string
	bound      bool
	aliasMatch bool
}

type probeBatchOutcome struct {
	changed      []probedReviewRepo
	gitCount     int
	mainCheckout bool
	unverified   bool
	firstErr     error
}

type resolvedReviewRepo struct {
	root         string
	rev          *proto.GitReview
	scope        string
	otherRepos   []string
	noRepo       bool
	noChange     bool
	occupied     bool
	mainCheckout bool
	unverified   bool
}

// skipReviewChildDiscovery blocks Priority 2 directory scanning on filesystem roots,
// system temporary roots, machine home directories, and any ancestor containing home.
func (s *Service) skipReviewChildDiscovery(ctx context.Context, machine, dir string, key func(string) string) bool {
	if !proto.NodeAbs(dir) || codereview.IsFilesystemRoot(dir) {
		return true
	}
	var home, homeReal string
	m, ok := s.machineByName(ctx, machine)
	if effective := s.effectiveBoardMachine(machine); !ok && effective != machine {
		m, ok = s.machineByName(ctx, effective)
	}
	if ok {
		home, homeReal = m.Home, m.HomeReal
	}
	return dispatchmatch.HostDir(dir, home, homeReal) || codereview.IsUnsafeChildDiscoveryDir(dir, home, homeReal, key)
}

func (s *Service) resolveReviewParentRealPath(ctx context.Context, machine, dir string) (string, error) {
	return codereview.ResolveParentRealPath(ctx, s.codeReviewHost(), machine, dir, reviewDiscoverListTimeout)
}

func (s *Service) verifyReviewRepoWorktree(ctx context.Context, machine, repoRoot, expectedLogical, expectedReal string, requireOurs bool, key func(string) string) (string, error) {
	return codereview.VerifyRepoWorktree(ctx, s.codeReviewHost(), machine, repoRoot, expectedLogical, expectedReal, requireOurs, key, whyReviewUnknown, whyReviewMain, reviewDiscoverListTimeout, reviewDiscoverProbeTimeout)
}

// collectBoundReviewRepos returns Priority 1 bound repository / workspace paths on
// run.MachineID, plus lowercased alias names from todo_repositories to prioritize
// matching depth-1 subdirectories under run.Cwd during Priority 2 discovery.
func (s *Service) collectBoundReviewRepos(ctx context.Context, t Todo, run AutoReview, parentReal string, key func(string) string) ([]reviewRepoCandidate, map[string]bool) {
	targetMachine := s.effectiveBoardMachine(run.MachineID)
	parentKey := key(run.Cwd)
	seen := map[string]bool{parentKey: true}
	if parentReal != "" {
		seen[key(parentReal)] = true
	}
	skipRepoIDs := map[string]bool{}
	skipPaths := map[string]bool{}
	markSkippedPath := func(raw string) {
		raw = strings.TrimSpace(raw)
		if !proto.NodeAbs(raw) {
			return
		}
		clean := proto.NodeClean(raw)
		skipPaths[key(clean)] = true
		if realMapped := codereview.MapPathToRealParent(clean, run.Cwd, parentReal, key); realMapped != "" {
			skipPaths[key(realMapped)] = true
		}
	}
	var out []reviewRepoCandidate
	add := func(raw string) {
		raw = strings.TrimSpace(raw)
		if !proto.NodeAbs(raw) {
			return
		}
		clean := proto.NodeClean(raw)
		k := key(clean)
		if k == "" || seen[k] || skipPaths[k] {
			return
		}
		realMapped := codereview.MapPathToRealParent(clean, run.Cwd, parentReal, key)
		if realMapped != "" && (seen[key(realMapped)] || skipPaths[key(realMapped)]) {
			return
		}
		seen[k] = true
		if realMapped != "" {
			seen[key(realMapped)] = true
		}
		out = append(out, reviewRepoCandidate{path: clean, realPath: realMapped, bound: true})
	}

	var resolvedWS *TaskWorkspaceResolved
	var planOpID string
	if p, i, err := s.currentPlanAssignment(ctx, t); err == nil && p != nil && i >= 0 && i < len(p.Tasks) {
		if w := p.Tasks[i].WorkspaceResolved; w != nil && s.effectiveBoardMachine(w.Machine) == targetMachine {
			resolvedWS = w
			planOpID = strings.TrimSpace(w.OperationID)
		}
	}

	var taskWorkspaces []*taskworkspace.Record
	if st, ok := s.store().(managedworkspace.OperationStore); ok {
		ops := []string{""}
		if planOpID != "" {
			ops = append(ops, planOpID)
		}
		seenOp := map[string]bool{}
		for _, op := range ops {
			rec, err := st.TaskWorkspace(ctx, t.ID, op)
			if err != nil || rec == nil || rec.State == "removed" {
				continue
			}
			if rec.OperationID != "" {
				if seenOp[rec.OperationID] {
					continue
				}
				seenOp[rec.OperationID] = true
			}
			if s.effectiveBoardMachine(rec.Plan.Source.MachineID) != targetMachine {
				continue
			}
			taskWorkspaces = append(taskWorkspaces, rec)
			for _, inst := range rec.Repositories {
				if inst.Removed || inst.State == "removed" || inst.State == "failed" {
					if inst.RepoID != "" {
						skipRepoIDs[inst.RepoID] = true
					}
					markSkippedPath(inst.Path)
				}
			}
		}
	}

	if resolvedWS != nil {
		for _, repo := range resolvedWS.Repositories {
			if repo.ResolvedCommit == "" || (repo.RepoID != "" && skipRepoIDs[repo.RepoID]) {
				continue
			}
			if proto.NodeAbs(repo.AbsolutePath) {
				add(repo.AbsolutePath)
			} else if joined, ok := codereview.SafeRelativeRepoPath(resolvedWS.Path, repo.RelativePath); ok {
				add(joined)
			}
		}
		add(resolvedWS.Path)
	}

	for _, rec := range taskWorkspaces {
		for _, inst := range rec.Repositories {
			if inst.Removed || inst.State == "removed" || inst.State == "failed" {
				continue
			}
			add(inst.Path)
		}
		if rec.State == "ready" {
			for _, rp := range rec.Plan.Repositories {
				if rp.RepoID != "" && skipRepoIDs[rp.RepoID] {
					continue
				}
				add(rp.AbsolutePath)
			}
			add(rec.Plan.RootPath)
		}
	}

	// Copy task-owned workspace claims without holding s.tasks.mu across any RPC/store work.
	var claimed []string
	prefix := targetMachine + "\x00"
	s.tasks.mu.Lock()
	for claim, owner := range s.tasks.workspaceClaims {
		if owner == t.ID {
			if dir, ok := strings.CutPrefix(claim, prefix); ok {
				claimed = append(claimed, dir)
			}
		}
	}
	s.tasks.mu.Unlock()
	slices.Sort(claimed)
	for _, dir := range claimed {
		add(dir)
	}

	var aliases map[string]bool
	if set, err := s.savedTodoRepositories(ctx, t.ID); err == nil && len(set.Repositories) > 0 {
		aliases = make(map[string]bool, len(set.Repositories)*2)
		for _, row := range set.Repositories {
			if name := strings.TrimSpace(row.DirectoryAlias); codereview.SafeChildName(name) {
				aliases[strings.ToLower(name)] = true
			}
			if def := strings.TrimSpace(repository.DefaultAlias(row.SourceSnapshot.Identity)); codereview.SafeChildName(def) {
				aliases[strings.ToLower(def)] = true
			}
		}
	}

	return out, aliases
}

func (s *Service) isBoundReviewRepo(ctx context.Context, t Todo, run AutoReview, repoRoot, parentReal string, key func(string) string) bool {
	rk := key(repoRoot)
	if rk == "" {
		return false
	}
	bound, _ := s.collectBoundReviewRepos(ctx, t, run, parentReal, key)
	for _, c := range bound {
		if key(c.path) == rk || (c.realPath != "" && key(c.realPath) == rk) {
			return true
		}
	}
	return false
}

func (s *Service) listChildReviewRepos(ctx context.Context, machine, parentDir, parentReal string, key func(string) string, seen map[string]bool, aliases map[string]bool, limit int) ([]reviewRepoCandidate, error) {
	if limit <= 0 || s.skipReviewChildDiscovery(ctx, machine, parentDir, key) || (parentReal != "" && s.skipReviewChildDiscovery(ctx, machine, parentReal, key)) {
		return nil, nil
	}
	paths, realPaths, aliasMatches, err := codereview.ListChildDirs(ctx, s.codeReviewHost(), machine, parentDir, parentReal, key, seen, aliases, limit, reviewDiscoverListTimeout)
	if err != nil {
		return nil, err
	}
	all := make([]reviewRepoCandidate, len(paths))
	for i := range paths {
		all[i] = reviewRepoCandidate{path: paths[i], realPath: realPaths[i], aliasMatch: aliasMatches[i], underParent: true}
	}
	return all, nil
}

func (s *Service) probeReviewRepos(ctx context.Context, machine, parentDir, parentReal string, candidates []reviewRepoCandidate, key func(string) string) probeBatchOutcome {
	if len(candidates) == 0 {
		return probeBatchOutcome{}
	}
	type probeResult struct {
		isGit        bool
		mainCheckout bool
		unverified   bool
		repo         probedReviewRepo
		err          error
	}
	results := make([]probeResult, len(candidates))
	jobs := make(chan int, len(candidates))
	for i := range candidates {
		jobs <- i
	}
	close(jobs)

	parentKey := key(parentDir)
	parentRealKey := ""
	if parentReal != "" {
		parentRealKey = key(parentReal)
	}
	host := s.codeReviewHost()
	workers := min(reviewDiscoverConcurrency, len(candidates))
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if err := ctx.Err(); err != nil {
					results[idx] = probeResult{err: err}
					continue
				}
				cand := candidates[idx]
				repoRoot, rev, scope, isGit, mainCheckout, unverified, err := codereview.ProbeRepoCandidate(
					ctx, host, machine, cand.path, cand.realPath, cand.bound, cand.underParent,
					parentKey, parentRealKey, key, whyReviewUnknown, whyReviewMain, reviewDiscoverListTimeout, reviewDiscoverProbeTimeout,
				)
				results[idx] = probeResult{
					isGit: isGit, mainCheckout: mainCheckout, unverified: unverified, err: err,
					repo: probedReviewRepo{root: repoRoot, rev: rev, scope: scope, bound: cand.bound, aliasMatch: cand.aliasMatch},
				}
			}
		}()
	}
	wg.Wait()

	seenRoots := map[string]bool{}
	var out probeBatchOutcome
	for _, r := range results {
		if r.err != nil {
			if out.firstErr == nil {
				out.firstErr = r.err
			}
			continue
		}
		if r.mainCheckout {
			out.mainCheckout = true
			continue
		}
		if r.unverified {
			out.unverified = true
			continue
		}
		if !r.isGit {
			continue
		}
		rk := key(r.repo.root)
		if seenRoots[rk] {
			continue
		}
		seenRoots[rk] = true
		out.gitCount++
		if len(r.repo.rev.Files) > 0 || r.repo.rev.Truncated {
			out.changed = append(out.changed, r.repo)
		}
	}
	return out
}

// discoveryExpired is the discovery deadline's error once its time has passed, whether or not the context's own timer
// has cancelled it yet: a child probe can come back with its own deadline error first, and a partial set of repositories
// must not be reviewed then (#26699).
func discoveryExpired(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

// resolveAutoReviewRepo resolves the real Git repository root(s) when run.Cwd is not a Git
// repository: Priority 1 checks bound task repositories/workspaces on run.MachineID; Priority 2
// safely inspects immediate depth-1 child directories under run.Cwd. Pure non-code tasks with
// no Git repository anywhere return noRepo=true so runAutoReview skips gracefully.
func (s *Service) resolveAutoReviewRepo(ctx context.Context, t Todo, run AutoReview, worker proto.Session, list []proto.Session) (resolvedReviewRepo, error) {
	dctx, cancel := context.WithTimeout(ctx, reviewDiscoverTimeout)
	defer cancel()

	key := s.taskDirKey(dctx, run.MachineID)
	parentReal, err := s.resolveReviewParentRealPath(dctx, run.MachineID, run.Cwd)
	if err != nil {
		return resolvedReviewRepo{}, err
	}
	seen := map[string]bool{key(run.Cwd): true}
	if parentReal != "" {
		seen[key(parentReal)] = true
	}

	boundCandidates, aliases := s.collectBoundReviewRepos(dctx, t, run, parentReal, key)
	if len(boundCandidates) > maxReviewDiscoverDirs {
		boundCandidates = boundCandidates[:maxReviewDiscoverDirs]
	}
	for _, c := range boundCandidates {
		seen[key(c.path)] = true
		if c.realPath != "" {
			seen[key(c.realPath)] = true
		}
	}

	var allChanged []probedReviewRepo
	totalGit := 0
	var firstErr error
	occupiedChanged := false
	mainCheckoutFound := false
	unverifiedFound := false

	filterEligible := func(repos []probedReviewRepo) []probedReviewRepo {
		var eligible []probedReviewRepo
		for _, r := range repos {
			if s.reviewDirOccupied(ctx, t.ID, worker, r.root, "", list) {
				occupiedChanged = true
				continue
			}
			eligible = append(eligible, r)
		}
		return eligible
	}

	if len(boundCandidates) > 0 {
		batch := s.probeReviewRepos(dctx, run.MachineID, run.Cwd, parentReal, boundCandidates, key)
		if err := discoveryExpired(dctx); err != nil {
			return resolvedReviewRepo{}, err
		}
		if batch.firstErr != nil {
			return resolvedReviewRepo{}, batch.firstErr
		}
		totalGit += batch.gitCount
		mainCheckoutFound = mainCheckoutFound || batch.mainCheckout
		unverifiedFound = unverifiedFound || batch.unverified
		allChanged = append(allChanged, filterEligible(batch.changed)...)
	}

	// Only scan depth-1 child directories when Priority 1 found no eligible changed repository.
	if len(allChanged) == 0 {
		remaining := maxReviewDiscoverDirs - len(boundCandidates)
		childCandidates, listErr := s.listChildReviewRepos(dctx, run.MachineID, run.Cwd, parentReal, key, seen, aliases, remaining)
		if listErr != nil {
			return resolvedReviewRepo{}, listErr
		}
		if len(childCandidates) > 0 {
			batch := s.probeReviewRepos(dctx, run.MachineID, run.Cwd, parentReal, childCandidates, key)
			totalGit += batch.gitCount
			mainCheckoutFound = mainCheckoutFound || batch.mainCheckout
			unverifiedFound = unverifiedFound || batch.unverified
			if firstErr == nil && batch.firstErr != nil {
				firstErr = batch.firstErr
			}
			allChanged = append(allChanged, filterEligible(batch.changed)...)
		}
	}

	if err := discoveryExpired(dctx); err != nil {
		return resolvedReviewRepo{}, err
	}
	if len(allChanged) > 0 {
		chosenIdx, outScope, otherRepos := codereview.SelectPrimaryRepo(
			len(allChanged),
			func(i int) string { return allChanged[i].root },
			func(i int) bool { return allChanged[i].bound },
			func(i int) bool { return allChanged[i].aliasMatch },
			func(i int) *proto.GitReview { return allChanged[i].rev },
			func(i int) string { return allChanged[i].scope },
			key,
		)
		chosen := allChanged[chosenIdx]
		return resolvedReviewRepo{root: chosen.root, rev: chosen.rev, scope: outScope, otherRepos: otherRepos}, nil
	}

	if firstErr != nil {
		return resolvedReviewRepo{}, firstErr
	}
	if mainCheckoutFound {
		return resolvedReviewRepo{mainCheckout: true}, nil
	}
	if unverifiedFound {
		return resolvedReviewRepo{unverified: true}, nil
	}
	if occupiedChanged {
		return resolvedReviewRepo{occupied: true}, nil
	}
	if totalGit > 0 {
		return resolvedReviewRepo{noChange: true}, nil
	}
	return resolvedReviewRepo{noRepo: true}, nil
}
