package cardpolicy

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/proto"
)

// ScopeMatchState is the three-state result of testing target paths against revoked standing scopes.
type ScopeMatchState struct{ state uint8 }

var (
	ScopeNoMatch = ScopeMatchState{0}
	ScopeMatch   = ScopeMatchState{1}
	ScopeUnknown = ScopeMatchState{2}
)

// revokedTarget records one verified physical/repository coordinate set inside a RevokedScope. The physical
// directory is kept either as resolvedCwd or, after byte-cap compaction, as the fixed-size resolvedCwdHash
// (pathDigest of resolvedCwd), which still matches every path inside that directory. overflowed marks a
// legacy target whose physical directory was dropped entirely; it can never prove a path disjoint.
type revokedTarget struct {
	resolvedCwd     string
	resolvedCwdHash string
	repoRel         string
	commonDirHash   string
	isRepo          bool
	overflowed      bool
}

type revokedTargetJSON struct {
	ResolvedCwd     string `json:"c,omitempty"`
	ResolvedCwdHash string `json:"d,omitempty"`
	RepoRel         string `json:"r,omitempty"`
	CommonDirHash   string `json:"h,omitempty"`
	IsRepo          bool   `json:"g,omitempty"`
	Overflowed      bool   `json:"o,omitempty"`
}

// RevokedScope records a durable (machine, directory) standing-authorization revocation with a compact
// repository-identity snapshot captured at revocation time. All fields stay unexported.
type RevokedScope struct {
	machine         string
	directory       string
	resolvedCwd     string
	resolvedCwdHash string
	repoRel         string
	commonDirHash   string
	isRepo          bool
	hasIdentity     bool
	overflowed      bool
	identityOnly    bool
	machineFallback bool
	// fallbackSeal chains the keys of every revocation a machine-fallback marker collapsed or absorbed, so
	// the marker's Key changes whenever it takes in another revocation.
	fallbackSeal string
	alt          *revokedTarget
}

type revokedScopeJSON struct {
	MachineID       string             `json:"machine_id"`
	Directory       string             `json:"directory"`
	ResolvedCwd     string             `json:"resolved_cwd,omitempty"`
	ResolvedCwdHash string             `json:"resolved_cwd_hash,omitempty"`
	Root            string             `json:"root,omitempty"`
	CommonDir       string             `json:"common_dir,omitempty"`
	RepoRel         string             `json:"repo_rel,omitempty"`
	CommonDirHash   string             `json:"common_dir_hash,omitempty"`
	IsRepo          bool               `json:"is_repo,omitempty"`
	HasIdentity     bool               `json:"has_identity,omitempty"`
	Overflowed      bool               `json:"overflowed,omitempty"`
	IdentityOnly    bool               `json:"identity_only,omitempty"`
	MachineFallback bool               `json:"machine_fallback,omitempty"`
	FallbackSeal    string             `json:"fallback_seal,omitempty"`
	Alt             *revokedTargetJSON `json:"alt,omitempty"`
}

func cloneRevokedScope(sc RevokedScope) RevokedScope {
	if sc.alt != nil {
		cp := *sc.alt
		sc.alt = &cp
	}
	return sc
}

func cloneRevokedScopes(scopes []RevokedScope) []RevokedScope {
	if scopes == nil {
		return nil
	}
	out := make([]RevokedScope, len(scopes))
	for i, sc := range scopes {
		out[i] = cloneRevokedScope(sc)
	}
	return out
}

func newRevokedTarget(id proto.RepositoryIdentity) revokedTarget {
	t := revokedTarget{resolvedCwd: id.Cwd, isRepo: id.IsRepo}
	if id.IsRepo {
		t.commonDirHash = commonDirDigest(id.CommonDir)
		t.repoRel = strings.TrimPrefix(id.Cwd, id.Root)
	}
	return t
}

func (t revokedTarget) valid() bool {
	switch {
	case t.overflowed:
	case t.resolvedCwd != "":
		if !path.IsAbs(t.resolvedCwd) || t.resolvedCwd != path.Clean(t.resolvedCwd) {
			return false
		}
	case len(t.resolvedCwdHash) != pathDigestLen:
		return false
	}
	if !t.isRepo {
		return !t.overflowed
	}
	return t.commonDirHash != "" && (t.repoRel == "" || strings.HasPrefix(t.repoRel, "/"))
}

// covers reports whether t's physical directory (kept as a path or as its digest) contains the absolute
// path p, compared once cleaned either way. A legacy overflowed target has no physical directory and never
// covers a path.
func (t revokedTarget) covers(p string) bool {
	if t.overflowed || !path.IsAbs(p) {
		return false
	}
	p = path.Clean(p)
	switch {
	case t.resolvedCwd != "":
		return standingDirContains(t.resolvedCwd, p)
	case t.resolvedCwdHash == "":
		return false
	}
	for dir := p; ; dir = path.Dir(dir) {
		if pathDigest(dir) == t.resolvedCwdHash {
			return true
		}
		if dir == "/" {
			return false
		}
	}
}

// names reports whether t's physical directory is exactly p.
func (t revokedTarget) names(p string) bool {
	if t.overflowed || p == "" {
		return false
	}
	if t.resolvedCwd != "" {
		return t.resolvedCwd == p
	}
	return t.resolvedCwdHash != "" && t.resolvedCwdHash == pathDigest(p)
}

// physicalContains reports whether broader's physical directory provably contains narrower's.
func physicalContains(broader, narrower revokedTarget) bool {
	switch {
	case broader.overflowed || narrower.overflowed:
		return false
	case narrower.resolvedCwd != "":
		return broader.covers(narrower.resolvedCwd)
	case broader.resolvedCwd != "":
		return narrower.names(broader.resolvedCwd)
	}
	return broader.resolvedCwdHash != "" && broader.resolvedCwdHash == narrower.resolvedCwdHash
}

// labelPath is how a card names t's physical directory: the path, or once compacted its repository
// ("repo#") or path digest ("path#") prefix.
func (t revokedTarget) labelPath() string {
	switch {
	case t.overflowed:
		return ""
	case t.resolvedCwd != "":
		return t.resolvedCwd
	case t.resolvedCwdHash == "":
		return ""
	case t.isRepo && t.commonDirHash != "":
		return "repo#" + t.commonDirHash[:min(8, len(t.commonDirHash))]
	}
	return "path#" + t.resolvedCwdHash[:min(8, len(t.resolvedCwdHash))]
}

// physicalKey is the physical part of a target's Key: the path, or "#" and its digest once compacted.
func (t revokedTarget) physicalKey() string {
	switch {
	case t.overflowed:
		return ""
	case t.resolvedCwd == "" && t.resolvedCwdHash != "":
		return "#" + t.resolvedCwdHash
	}
	return t.resolvedCwd
}

// digestSaving is how many stored bytes replacing resolvedCwd with its digest saves, counting the path as
// encoded JSON (escaping makes a short path with "<", "&" or quotes long): an alt target's "c" and "d" keys
// are the same length, a primary target's "resolved_cwd_hash" key is 5 bytes longer.
func (t revokedTarget) digestSaving(alt bool) int {
	if t.overflowed || t.resolvedCwd == "" {
		return 0
	}
	encoded, err := json.Marshal(t.resolvedCwd)
	if err != nil {
		return 0
	}
	saving := len(encoded) - len(`""`) - pathDigestLen
	if !alt {
		saving -= len("_hash")
	}
	return saving
}

const pathDigestLen = 20

// pathDigest is the fixed-size (120-bit) digest kept for a compacted physical directory.
func pathDigest(p string) string {
	sum := sha256.Sum256([]byte("persona-revoked-path\x00" + p))
	return base64.RawURLEncoding.EncodeToString(sum[:15])
}

func (r RevokedScope) primaryTarget() revokedTarget {
	return revokedTarget{
		resolvedCwd:     r.resolvedCwd,
		resolvedCwdHash: r.resolvedCwdHash,
		repoRel:         r.repoRel,
		commonDirHash:   r.commonDirHash,
		isRepo:          r.isRepo,
		overflowed:      r.overflowed,
	}
}

func (r *RevokedScope) setPrimaryTarget(t revokedTarget) {
	r.resolvedCwd = t.resolvedCwd
	r.resolvedCwdHash = t.resolvedCwdHash
	r.repoRel = t.repoRel
	r.commonDirHash = t.commonDirHash
	r.isRepo = t.isRepo
	r.overflowed = t.overflowed
}

func (r *RevokedScope) setAltIdentity(id proto.RepositoryIdentity) {
	if !ValidCapturedIdentity(id) {
		return
	}
	t := newRevokedTarget(id)
	r.alt = &t
}

func commonDirDigest(commonDir string) string {
	if commonDir == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(commonDir))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func repoRelCovers(broaderRel, narrowerRel string) bool {
	if broaderRel == "" {
		return true
	}
	return broaderRel == narrowerRel || strings.HasPrefix(narrowerRel, broaderRel+"/")
}

func (r RevokedScope) MarshalJSON() ([]byte, error) {
	w := revokedScopeJSON{
		MachineID:       r.machine,
		Directory:       r.directory,
		RepoRel:         r.repoRel,
		CommonDirHash:   r.commonDirHash,
		IsRepo:          r.isRepo,
		HasIdentity:     r.hasIdentity,
		Overflowed:      r.overflowed,
		IdentityOnly:    r.identityOnly,
		MachineFallback: r.machineFallback,
		FallbackSeal:    r.fallbackSeal,
	}
	if !r.overflowed {
		w.ResolvedCwd, w.ResolvedCwdHash = r.resolvedCwd, r.resolvedCwdHash
	}
	if r.alt != nil {
		alt := &revokedTargetJSON{
			RepoRel:       r.alt.repoRel,
			CommonDirHash: r.alt.commonDirHash,
			IsRepo:        r.alt.isRepo && r.alt.commonDirHash == "", // "h" already says it is a repository
			Overflowed:    r.alt.overflowed,
		}
		if !r.alt.overflowed {
			alt.ResolvedCwd, alt.ResolvedCwdHash = r.alt.resolvedCwd, r.alt.resolvedCwdHash
		}
		w.Alt = alt
	}
	return json.Marshal(w)
}

func (r *RevokedScope) UnmarshalJSON(raw []byte) error {
	var w revokedScopeJSON
	if err := json.Unmarshal(raw, &w); err != nil {
		return err
	}
	hash := w.CommonDirHash
	if hash == "" && w.CommonDir != "" {
		hash = commonDirDigest(w.CommonDir)
	}
	rel := w.RepoRel
	if rel == "" && w.IsRepo && w.Root != "" && w.ResolvedCwd != "" && belowNonRootDir(w.Root, w.ResolvedCwd) {
		rel = strings.TrimPrefix(w.ResolvedCwd, w.Root)
	}
	var alt *revokedTarget
	if w.Alt != nil {
		alt = &revokedTarget{
			resolvedCwd:     w.Alt.ResolvedCwd,
			resolvedCwdHash: w.Alt.ResolvedCwdHash,
			repoRel:         w.Alt.RepoRel,
			commonDirHash:   w.Alt.CommonDirHash,
			isRepo:          w.Alt.IsRepo || w.Alt.CommonDirHash != "",
			overflowed:      w.Alt.Overflowed,
		}
	}
	*r = RevokedScope{
		machine:         w.MachineID,
		directory:       w.Directory,
		resolvedCwd:     w.ResolvedCwd,
		resolvedCwdHash: w.ResolvedCwdHash,
		repoRel:         rel,
		commonDirHash:   hash,
		isRepo:          w.IsRepo,
		hasIdentity:     w.HasIdentity,
		overflowed:      w.Overflowed,
		identityOnly:    w.IdentityOnly,
		machineFallback: w.MachineFallback,
		fallbackSeal:    w.FallbackSeal,
		alt:             alt,
	}
	return nil
}

const (
	// MaxRevokedScopes bounds retained directory revocation entries (including room reserved for active directory grants).
	MaxRevokedScopes = 64
	// MaxRevokedScopesBytes bounds serialized JSON bytes for retained directory revocation entries.
	MaxRevokedScopesBytes = 16384
)

// RevokedScopeSelector names one retained revocation for selective owner-approved reconciliation.
// All fields stay unexported; JSON unmarshaling accepts machine_id, directory, and optional resolved_cwd.
type RevokedScopeSelector struct {
	machine     string
	directory   string
	resolvedCwd string
}

// NewRevokedScopeSelector constructs a selector for selective revocation removal.
func NewRevokedScopeSelector(machine, directory, resolvedCwd string) RevokedScopeSelector {
	return RevokedScopeSelector{machine: machine, directory: directory, resolvedCwd: resolvedCwd}
}

func (s *RevokedScopeSelector) UnmarshalJSON(raw []byte) error {
	var w struct {
		MachineID   string `json:"machine_id"`
		Directory   string `json:"directory"`
		ResolvedCwd string `json:"resolved_cwd,omitempty"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return err
	}
	*s = RevokedScopeSelector{machine: w.MachineID, directory: w.Directory, resolvedCwd: w.ResolvedCwd}
	return nil
}

// RevokedScopeInput carries a removed or active directory grant's coordinates plus any verified identity
// captured while the grant was live (used as fallback if the node is offline during revocation).
type RevokedScopeInput struct {
	machine       string
	directory     string
	savedIdentity *proto.RepositoryIdentity
}

// NewRevokedScopeInput constructs a RevokedScopeInput for standing revocation updates or capacity checks.
func NewRevokedScopeInput(machine, directory string, savedIdentity *proto.RepositoryIdentity) RevokedScopeInput {
	return RevokedScopeInput{machine: machine, directory: directory, savedIdentity: savedIdentity}
}

// RevokedScopePairs extracts (machine, directory) pairs from RevokedScopeInput slices.
func RevokedScopePairs(inputs []RevokedScopeInput) [][2]string {
	out := make([][2]string, 0, len(inputs))
	for _, in := range inputs {
		out = append(out, [2]string{in.machine, in.directory})
	}
	return out
}

// ValidRepoIdentity reports whether id is a well-formed, normalized version-1 repository identity.
func ValidRepoIdentity(id proto.RepositoryIdentity) bool { return validRepoIdentity(id) }

// ValidCapturedIdentity reports whether id is trustworthy to persist as a captured grant or revocation
// snapshot: either a valid Git repository identity or a node-verified non-repository (NonRepoVerified).
// Legacy nodes returning IsRepo=false without NonRepoVerified are never treated as verified non-repos.
func ValidCapturedIdentity(id proto.RepositoryIdentity) bool {
	return validRepoIdentity(id) && (id.IsRepo || id.NonRepoVerified)
}

// SameVerifiedIdentity reports whether a and b represent the same verified physical and repository coordinates.
func SameVerifiedIdentity(a, b proto.RepositoryIdentity) bool {
	if !ValidCapturedIdentity(a) || !ValidCapturedIdentity(b) {
		return false
	}
	if a.IsRepo != b.IsRepo || a.Cwd != b.Cwd {
		return false
	}
	return !a.IsRepo || (a.Root == b.Root && a.CommonDir == b.CommonDir)
}

func validRepoIdentity(id proto.RepositoryIdentity) bool {
	if id.Version != 1 || !path.IsAbs(id.Cwd) || id.Cwd != path.Clean(id.Cwd) {
		return false
	}
	if !id.IsRepo {
		return true
	}
	return path.IsAbs(id.Root) && id.Root == path.Clean(id.Root) &&
		path.IsAbs(id.CommonDir) && id.CommonDir == path.Clean(id.CommonDir) &&
		belowNonRootDir(id.Root, id.Cwd)
}

func (r RevokedScope) validSnapshot() bool {
	if r.machineFallback || !r.hasIdentity {
		return false
	}
	if !r.primaryTarget().valid() {
		return false
	}
	if r.alt != nil && !r.alt.valid() {
		return false
	}
	return true
}

// Label returns a concise human-readable identifier for approval cards and audit descriptions.
// For identity_only entries (a former target left behind after an alias repoint), only the physical
// target or repository identifier is shown so the card does not imply the re-granted alias is blocked.
// Both physical targets of a retargeted grant are listed.
func (r RevokedScope) Label() string {
	if r.machineFallback {
		return fmt.Sprintf("%s:*", r.machine)
	}
	var physical []string
	for _, t := range []*revokedTarget{new(r.primaryTarget()), r.alt} {
		if !r.hasIdentity || t == nil {
			continue
		}
		if shown := t.labelPath(); shown != "" && (r.identityOnly || !t.names(r.directory)) && !slices.Contains(physical, shown) {
			physical = append(physical, shown)
		}
	}
	switch {
	case r.identityOnly && len(physical) > 0:
		return fmt.Sprintf("%s:%s", r.machine, strings.Join(physical, ", "))
	case r.identityOnly && r.commonDirHash != "":
		return fmt.Sprintf("%s:repo#%s", r.machine, r.commonDirHash[:min(8, len(r.commonDirHash))])
	case r.identityOnly && r.resolvedCwdHash != "":
		return fmt.Sprintf("%s:path#%s", r.machine, r.resolvedCwdHash[:min(8, len(r.resolvedCwdHash))])
	case len(physical) > 0:
		return fmt.Sprintf("%s:%s (%s)", r.machine, r.directory, strings.Join(physical, ", "))
	}
	return fmt.Sprintf("%s:%s", r.machine, r.directory)
}

// Key returns a deterministic compact scope key invariant across JSON round-trips.
// A machine-fallback marker's key also covers its seal, so absorbing another revocation changes it.
func (r RevokedScope) Key() string {
	raw := fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%s\x00%t\x00%t\x00%t\x00%t",
		r.machine, r.directory, r.primaryTarget().physicalKey(), r.repoRel, r.commonDirHash, r.isRepo, r.hasIdentity, r.overflowed, r.identityOnly)
	if r.machineFallback || r.alt != nil {
		raw += fmt.Sprintf("\x00%t", r.machineFallback)
		if r.machineFallback {
			raw += "\x00" + r.fallbackSeal
		}
		if r.alt != nil {
			raw += fmt.Sprintf("\x00%s\x00%s\x00%s\x00%t\x00%t",
				r.alt.physicalKey(), r.alt.repoRel, r.alt.commonDirHash, r.alt.isRepo, r.alt.overflowed)
		}
	}
	sum := sha256.Sum256([]byte(raw))
	return "rs_" + base64.RawURLEncoding.EncodeToString(sum[:12])
}

// UnverifiedTargetKey returns a deterministic key naming one exact target path whose identity could not be
// verified when the owner saw the card. Owner Start exempts only that exact path while it remains unverified
// (including skipping identity-less offline_both and overflowed entries while unreadable, never a
// machine-fallback marker or a revoked directory containing the path, literal or physical, whose current key
// was not confirmed too, never another path, and never a path whose identity later becomes readable inside a
// revoked scope).
func UnverifiedTargetKey(machine, dir string) string {
	sum := sha256.Sum256([]byte(machine + "\x00" + dir))
	return "ut_" + base64.RawURLEncoding.EncodeToString(sum[:12])
}

// UnverifiedWorktreeKey returns a deterministic key naming one engine-created new-worktree checkout by
// (machine, sourceDir, branch) when its Git identity cannot be read. Owner Start exempts only an unreadable
// engine-created checkout for the same (machine, sourceDir, branch), including skipping offline_both and
// overflowed entries while unreadable; a checkout path inside a revoked directory (literal or physical), a
// machine-fallback marker, literal revoked directory matches and readable paths in a revoked repository
// still hold until their own keys are confirmed.
func UnverifiedWorktreeKey(machine, sourceDir, branch string) string {
	sum := sha256.Sum256([]byte(machine + "\x00" + sourceDir + "\x00" + branch))
	return "utw_" + base64.RawURLEncoding.EncodeToString(sum[:12])
}

// WorktreeUnverifiedAliases maps an engine-created new-worktree checkout path to its UnverifiedWorktreeKey.
func WorktreeUnverifiedAliases(machine, sourceDir, checkout, branch string) map[string]string {
	if machine == "" || sourceDir == "" || checkout == "" || checkout == sourceDir || branch == "" {
		return nil
	}
	return map[string]string{checkout: UnverifiedWorktreeKey(machine, sourceDir, branch)}
}

// CaptureVerifiedIdentity reads and validates a target directory's repository identity when online.
func CaptureVerifiedIdentity(read func(machine, dir string) (proto.RepositoryIdentity, bool), machine, dir string) *proto.RepositoryIdentity {
	if read == nil {
		return nil
	}
	if id, ok := read(machine, dir); ok && ValidCapturedIdentity(id) {
		cp := id
		return &cp
	}
	return nil
}

// PrepareStandingRevokedBase applies explicit clear or selective removal to beforeRevoked.
func PrepareStandingRevokedBase(before []RevokedScope, clearRevoked bool, removeRevoked []RevokedScopeSelector) ([]RevokedScope, []RevokedScope) {
	if clearRevoked {
		return nil, nil
	}
	if len(removeRevoked) > 0 {
		return RemoveRevokedScopes(before, removeRevoked)
	}
	return before, nil
}

// RevokedHistoryRemovalDescriptions returns the approval-card lines for cleared or selectively removed revocations.
func RevokedHistoryRemovalDescriptions(clearedRevoked bool, beforeCount int, removedSelected []RevokedScope) []string {
	var out []string
	if clearedRevoked {
		out = append(out, fmt.Sprintf("revoked history (%d)", beforeCount))
	}
	for _, sc := range removedSelected {
		out = append(out, "revoked scope "+sc.Label())
	}
	return out
}

// StandingGrantDiff partitions before and after grants by ID and collects all non-empty machine IDs.
func StandingGrantDiff[T any](before, after []T, idOf, machineOf func(T) string) (removed, added []T, machines []string) {
	has := func(gs []T, id string) bool {
		return slices.ContainsFunc(gs, func(g T) bool { return idOf(g) == id })
	}
	for _, g := range before {
		if m := machineOf(g); m != "" {
			machines = append(machines, m)
		}
		if !has(after, idOf(g)) {
			removed = append(removed, g)
		}
	}
	for _, g := range after {
		if m := machineOf(g); m != "" {
			machines = append(machines, m)
		}
		if !has(before, idOf(g)) {
			added = append(added, g)
		}
	}
	return removed, added, machines
}

// RetryOpenPlanStandingKeyWrite retries version-checked persistence of late-admission confirmed scope
// keys onto an open plan up to 3 attempts, logging read, write, and conflict failures.
func RetryOpenPlanStandingKeyWrite(planID string, attemptWrite func() (done, conflict bool, err error), logf func(string, ...any)) {
	const maxAttempts = 3
	for attempt := range maxAttempts {
		done, conflict, err := attemptWrite()
		if err != nil {
			logf("plan %s: persist standing confirmation keys: %v", planID, err)
			return
		}
		if done || !conflict {
			return
		}
		if attempt == maxAttempts-1 {
			logf("plan %s: persist standing confirmation keys: version conflict after %d attempts", planID, maxAttempts)
		}
	}
}

// FilterRevokedScopes returns scopes excluding any entry whose Key appears in confirmedKeys.
func FilterRevokedScopes(scopes []RevokedScope, confirmedKeys []string) []RevokedScope {
	if len(scopes) == 0 || len(confirmedKeys) == 0 {
		return scopes
	}
	confirmed := make(map[string]bool, len(confirmedKeys))
	for _, k := range confirmedKeys {
		confirmed[k] = true
	}
	var out []RevokedScope
	for _, sc := range scopes {
		if !confirmed[sc.Key()] {
			out = append(out, sc)
		}
	}
	return out
}

// MergeScopeKeys returns a deduplicated union of scope keys preserving order.
func MergeScopeKeys(base, extra []string) []string {
	if len(base) == 0 && len(extra) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(base)+len(extra))
	out := make([]string, 0, len(base)+len(extra))
	for _, list := range [][]string{base, extra} {
		for _, k := range list {
			if k != "" && !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}

// CarryForwardGrantIdentity returns a freshly verified identity from read when available, or otherwise
// carries forward the verified saved identity of a removed grant for the exact same (machine, directory).
func CarryForwardGrantIdentity(machine, directory string, removed []RevokedScopeInput, read func(machine, dir string) (proto.RepositoryIdentity, bool)) *proto.RepositoryIdentity {
	if read != nil {
		if id, ok := read(machine, directory); ok && ValidCapturedIdentity(id) {
			cp := id
			return &cp
		}
	}
	for _, rem := range removed {
		if rem.machine == machine && rem.directory == directory && rem.savedIdentity != nil && ValidCapturedIdentity(*rem.savedIdentity) {
			cp := *rem.savedIdentity
			return &cp
		}
	}
	return nil
}

// NewRevokedScope builds a RevokedScope preserving the exact validated machine and directory names.
// Only verified snapshots (Git repo or NonRepoVerified non-repo) populate physical/repository coordinates.
func NewRevokedScope(machine, directory string, id *proto.RepositoryIdentity) (RevokedScope, bool) {
	if machine == "" || directory == "" || strings.ContainsRune(machine, '\n') || strings.ContainsRune(directory, '\n') {
		return RevokedScope{}, false
	}
	sc := RevokedScope{machine: machine, directory: directory}
	if id != nil && ValidCapturedIdentity(*id) {
		sc.hasIdentity = true
		sc.resolvedCwd = id.Cwd
		sc.isRepo = id.IsRepo
		if id.IsRepo {
			sc.commonDirHash = commonDirDigest(id.CommonDir)
			sc.repoRel = strings.TrimPrefix(id.Cwd, id.Root)
		}
	}
	return sc, true
}

func targetSubsumes(broader, narrower revokedTarget) bool {
	if !broader.valid() || !narrower.valid() || !physicalContains(broader, narrower) {
		return false
	}
	if !narrower.isRepo {
		return true
	}
	return broader.isRepo && broader.commonDirHash == narrower.commonDirHash && repoRelCovers(broader.repoRel, narrower.repoRel)
}

func scopeCoversTarget(sc RevokedScope, target revokedTarget) bool {
	if targetSubsumes(sc.primaryTarget(), target) {
		return true
	}
	return sc.alt != nil && targetSubsumes(*sc.alt, target)
}

// scopeProvablySubsumes reports whether broader provably covers every coordinate narrower protects,
// including literal directory spelling, physical descendants, and (when narrower is a Git repository)
// all external linked worktrees sharing narrower's CommonDir. A non-Git parent never subsumes a child
// Git repository, and a parent never erases a child's distinct alias spelling.
func scopeProvablySubsumes(broader, narrower RevokedScope) bool {
	if broader.machine != narrower.machine || !broader.validSnapshot() || !narrower.validSnapshot() || broader.overflowed || narrower.overflowed {
		return false
	}
	if !narrower.identityOnly && (broader.identityOnly || !standingDirContains(broader.directory, narrower.directory)) {
		return false
	}
	if !scopeCoversTarget(broader, narrower.primaryTarget()) {
		return false
	}
	return narrower.alt == nil || scopeCoversTarget(broader, *narrower.alt)
}

// regrantCoversTarget reports whether an explicitly owner-reapproved verified grant identity covers
// every coordinate protected by target. Non-Git parents never clear child Git repo revocations; a
// compacted repository target (repo_rel shrunk, physical directory kept as a digest) is cleared when the
// owner re-approves an equal or broader scope of the same repository. A legacy overflowed target, whose
// physical directory is gone, needs explicit reconciliation.
func regrantCoversTarget(grant proto.RepositoryIdentity, target revokedTarget) bool {
	if !ValidCapturedIdentity(grant) || !target.valid() || target.overflowed {
		return false
	}
	if !target.isRepo {
		if grant.Cwd == "/" {
			// Approved by name, a grant that resolves to the filesystem root does not clear the whole machine.
			return target.names("/")
		}
		return physicalContains(newRevokedTarget(grant), target)
	}
	return grant.IsRepo && commonDirDigest(grant.CommonDir) == target.commonDirHash &&
		repoRelCovers(strings.TrimPrefix(grant.Cwd, grant.Root), target.repoRel)
}

// AppendRevokedScope appends sc and compacts only entries provably subsumed on every protected coordinate.
// Distinct physical/repository identities under the same alias spelling are always preserved, and live
// denials are never overwritten or evicted.
func AppendRevokedScope(scopes []RevokedScope, sc RevokedScope) []RevokedScope {
	if sc.machine == "" || sc.directory == "" {
		return scopes
	}
	for i, existing := range scopes {
		if existing.machine == sc.machine && existing.machineFallback {
			// The marker cannot record sc, so it reseals: every key confirmed before this revocation stops matching.
			out := cloneRevokedScopes(scopes)
			out[i].fallbackSeal = chainFallbackSeal(existing.fallbackSeal, sc.Key())
			return out
		}
	}
	out := make([]RevokedScope, 0, len(scopes)+1)
	for _, existing := range scopes {
		if !sc.hasIdentity && !existing.hasIdentity && !sc.machineFallback && !existing.machineFallback &&
			existing.machine == sc.machine && existing.directory == sc.directory {
			return cloneRevokedScopes(scopes)
		}
		if sc.hasIdentity && existing.hasIdentity && existing.machine == sc.machine {
			if scopeProvablySubsumes(existing, sc) {
				return cloneRevokedScopes(scopes)
			}
			if scopeProvablySubsumes(sc, existing) {
				continue
			}
		}
		out = append(out, cloneRevokedScope(existing))
	}
	out = append(out, cloneRevokedScope(sc))
	return out
}

// ClearRegrantedScope removes revoked scopes provably covered by an explicitly owner-regranted scope.
// Unresolved (!hasIdentity) or machine-fallback entries are never cleared automatically and require
// explicit owner reconciliation (remove_revoked_scopes / clear_revoked_scopes). When a repointed alias
// is explicitly re-approved for a different verified target, any retained prior target under the same
// alias spelling becomes identity_only so the old target remains blocked without blocking the new one.
func ClearRegrantedScope(scopes []RevokedScope, machine, directory string, id *proto.RepositoryIdentity) []RevokedScope {
	if len(scopes) == 0 || machine == "" || directory == "" || id == nil || !ValidCapturedIdentity(*id) {
		return scopes
	}
	var out []RevokedScope
	for _, sc := range scopes {
		if sc.machine != machine || sc.machineFallback || !sc.hasIdentity {
			out = append(out, cloneRevokedScope(sc))
			continue
		}
		primaryCovered := regrantCoversTarget(*id, sc.primaryTarget())
		if sc.alt == nil {
			if primaryCovered {
				continue
			}
			cp := cloneRevokedScope(sc)
			if !cp.identityOnly && cp.directory == directory && cp.validSnapshot() {
				cp.identityOnly = true
			}
			out = append(out, cp)
			continue
		}
		altCovered := regrantCoversTarget(*id, *sc.alt)
		if primaryCovered && altCovered {
			continue
		}
		cp := cloneRevokedScope(sc)
		if primaryCovered {
			cp.setPrimaryTarget(*cp.alt)
			cp.alt = nil
		} else if altCovered {
			cp.alt = nil
		}
		if !cp.identityOnly && cp.directory == directory && cp.validSnapshot() {
			cp.identityOnly = true
		}
		out = append(out, cp)
	}
	return out
}

// RemoveRevokedScopes selectively removes entries matching selectors (for explicit owner-approved
// reconciliation) and returns the remaining scopes plus the removed entries for card display. A selector
// whose resolved_cwd names only one target of a retargeted entry removes just that target.
func RemoveRevokedScopes(scopes []RevokedScope, selectors []RevokedScopeSelector) (remaining, removed []RevokedScope) {
	if len(scopes) == 0 || len(selectors) == 0 {
		return cloneRevokedScopes(scopes), nil
	}
	for _, sc := range scopes {
		whole, primary, alt := false, false, false
		for _, sel := range selectors {
			namesPhysical := sc.identityOnly && (sc.primaryTarget().names(sel.directory) || (sc.alt != nil && sc.alt.names(sel.directory)))
			if sel.machine == "" || sel.directory == "" || sc.machine != sel.machine || (sc.directory != sel.directory && !namesPhysical) {
				continue
			}
			whole = whole || sel.resolvedCwd == ""
			primary = primary || sc.primaryTarget().names(sel.resolvedCwd)
			alt = alt || (sc.alt != nil && sc.alt.names(sel.resolvedCwd))
		}
		kept, gone := cloneRevokedScope(sc), cloneRevokedScope(sc)
		switch {
		case whole || (primary && (sc.alt == nil || alt)):
			removed = append(removed, gone)
			continue
		case primary:
			kept.setPrimaryTarget(*sc.alt)
			kept.alt, gone.alt = nil, nil
			removed = append(removed, gone)
		case alt:
			gone.setPrimaryTarget(*sc.alt)
			kept.alt, gone.alt = nil, nil
			removed = append(removed, gone)
		}
		remaining = append(remaining, kept)
	}
	return remaining, removed
}

// UpdateRevokedScopes computes net scope changes without saved grant snapshots.
func UpdateRevokedScopes(base []RevokedScope, removed, added [][2]string, read func(machine, dir string) (proto.RepositoryIdentity, bool)) []RevokedScope {
	inputs := make([]RevokedScopeInput, 0, len(removed))
	for _, pair := range removed {
		inputs = append(inputs, NewRevokedScopeInput(pair[0], pair[1], nil))
	}
	return UpdateRevokedScopesWithSnapshots(base, inputs, added, read)
}

// UpdateRevokedScopesWithSnapshots computes net scope changes:
//   - Replacing a grant for the same (machine, directory) in one edit is treated as an edit and records the
//     previous identity as revoked only when online verification confirms the alias now points elsewhere.
//   - Removing a grant preserves its saved live identity as a mandatory protection floor (never replaced by a
//     moved online target or legacy negative), records any distinct current verified target in the same entry
//     so one retargeted grant occupies one slot instead of two, and when no saved identity exists on a legacy
//     node (valid non-repo without NonRepoVerified) scopes the hold to that directory itself rather than the
//     whole machine.
//   - Newly added verified grants clear scopes they provably cover; boundRevokedScopes keeps the result
//     within both caps.
func UpdateRevokedScopesWithSnapshots(base []RevokedScope, removed []RevokedScopeInput, added [][2]string, read func(machine, dir string) (proto.RepositoryIdentity, bool)) []RevokedScope {
	out, _ := updateRevokedScopes(base, removed, added, read)
	return out
}

// updateRevokedScopes is UpdateRevokedScopesWithSnapshots that also counts the added grants that cleared at
// least one whole revoked entry (owner re-approvals).
func updateRevokedScopes(base []RevokedScope, removed []RevokedScopeInput, added [][2]string, read func(machine, dir string) (proto.RepositoryIdentity, bool)) ([]RevokedScope, int) {
	type cacheEntry struct {
		id proto.RepositoryIdentity
		ok bool
	}
	cache := map[[2]string]cacheEntry{}
	readRaw := func(pair [2]string) (proto.RepositoryIdentity, bool) {
		if read == nil {
			return proto.RepositoryIdentity{}, false
		}
		if c, seen := cache[pair]; seen {
			return c.id, c.ok
		}
		id, ok := read(pair[0], pair[1])
		ok = ok && validRepoIdentity(id)
		cache[pair] = cacheEntry{id: id, ok: ok}
		return id, ok
	}
	readVerified := func(pair [2]string) *proto.RepositoryIdentity {
		id, ok := readRaw(pair)
		if !ok || !ValidCapturedIdentity(id) {
			return nil
		}
		return &id
	}
	addedExact := make(map[[2]string]bool, len(added))
	for _, pair := range added {
		addedExact[pair] = true
	}
	scopes := cloneRevokedScopes(base)
	for _, rem := range removed {
		pair := [2]string{rem.machine, rem.directory}
		var savedID *proto.RepositoryIdentity
		if rem.savedIdentity != nil && ValidCapturedIdentity(*rem.savedIdentity) {
			cp := *rem.savedIdentity
			savedID = &cp
		}
		rawID, rawOK := readRaw(pair)
		var curID *proto.RepositoryIdentity
		if rawOK && ValidCapturedIdentity(rawID) {
			cp := rawID
			curID = &cp
		}
		if addedExact[pair] {
			if savedID != nil && curID != nil && !SameVerifiedIdentity(*savedID, *curID) {
				if sc, ok := NewRevokedScope(rem.machine, rem.directory, savedID); ok {
					sc.identityOnly = true
					scopes = AppendRevokedScope(scopes, sc)
				}
			}
			continue
		}
		if savedID != nil {
			if sc, ok := NewRevokedScope(rem.machine, rem.directory, savedID); ok {
				if curID != nil && !SameVerifiedIdentity(*savedID, *curID) {
					sc.setAltIdentity(*curID)
				}
				scopes = AppendRevokedScope(scopes, sc)
			}
			continue
		}
		if curID != nil {
			if sc, ok := NewRevokedScope(rem.machine, rem.directory, curID); ok {
				scopes = AppendRevokedScope(scopes, sc)
			}
		} else if rawOK && !rawID.IsRepo {
			// Legacy node returning a resolved non-repo without NonRepoVerified: scope the hold to the
			// directory itself (and its physical descendants) without expanding to the entire machine.
			if sc, ok := NewRevokedScope(rem.machine, rem.directory, nil); ok {
				sc.hasIdentity, sc.resolvedCwd, sc.isRepo = true, rawID.Cwd, false
				scopes = AppendRevokedScope(scopes, sc)
			}
		} else if sc, ok := NewRevokedScope(rem.machine, rem.directory, nil); ok {
			scopes = AppendRevokedScope(scopes, sc)
		}
	}
	reapproved := 0
	for _, pair := range added {
		before := len(scopes)
		if scopes = ClearRegrantedScope(scopes, pair[0], pair[1], readVerified(pair)); len(scopes) < before {
			reapproved++
		}
	}
	return boundRevokedScopes(scopes), reapproved
}

// boundRevokedScopes enforces MaxRevokedScopes and MaxRevokedScopesBytes without dropping protection:
//  0. Merge two entries for the same (machine, directory) into one entry with an alt target: older
//     histories stored a retargeted grant's saved and current targets as two entries.
//  1. Shrink repo_rel to "" (whole-repository scope) on repository targets, longest first.
//  2. Replace resolved_cwd with its fixed-size digest on any target, longest first. The digest still
//     matches every path inside that directory, so nested repositories, submodules and other paths
//     there stay held while unrelated directories on the same machine stay cardless.
//  3. Only if still over a cap, collapse one machine (the one with the most entries for the entry cap,
//     the heaviest for the byte cap) into one machine-level "needs owner check" marker whose seal
//     chains the collapsed keys.
func boundRevokedScopes(scopes []RevokedScope) []RevokedScope {
	if len(scopes) <= MaxRevokedScopes && revokedScopesSize(scopes) <= MaxRevokedScopesBytes {
		return scopes
	}
	out := mergeRetargetedPairs(scopes)
	repoRelWeight := func(t revokedTarget, _ bool) int {
		if t.isRepo && t.commonDirHash != "" {
			return len(t.repoRel)
		}
		return 0
	}
	for i, alt := longestTarget(out, repoRelWeight); i >= 0 && revokedScopesSize(out) > MaxRevokedScopesBytes; i, alt = longestTarget(out, repoRelWeight) {
		out[i].editTarget(alt, func(t *revokedTarget) { t.repoRel = "" })
	}
	physicalWeight := revokedTarget.digestSaving
	for i, alt := longestTarget(out, physicalWeight); i >= 0 && revokedScopesSize(out) > MaxRevokedScopesBytes; i, alt = longestTarget(out, physicalWeight) {
		out[i].editTarget(alt, func(t *revokedTarget) { t.resolvedCwdHash, t.resolvedCwd = pathDigest(t.resolvedCwd), "" })
	}
	for len(out) > MaxRevokedScopes || revokedScopesSize(out) > MaxRevokedScopesBytes {
		type stats struct{ bytes, count int }
		byMachine := map[string]stats{}
		for _, sc := range out {
			if !sc.machineFallback {
				st := byMachine[sc.machine]
				st.bytes, st.count = st.bytes+revokedScopesSize([]RevokedScope{sc}), st.count+1
				byMachine[sc.machine] = st
			}
		}
		if len(byMachine) == 0 {
			break
		}
		byCount, target, best := len(out) > MaxRevokedScopes, "", stats{}
		for m, st := range byMachine {
			a, b := [2]int{st.bytes, st.count}, [2]int{best.bytes, best.count}
			if byCount {
				a, b = [2]int{st.count, st.bytes}, [2]int{best.count, best.bytes}
			}
			if target == "" || a[0] > b[0] || (a[0] == b[0] && (a[1] > b[1] || (a[1] == b[1] && m < target))) {
				target, best = m, st
			}
		}
		next, seal := make([]RevokedScope, 0, len(out)-best.count+1), ""
		for _, sc := range out {
			switch {
			case sc.machine != target:
				next = append(next, sc)
			case sc.machineFallback:
				seal = chainFallbackSeal(seal, sc.fallbackSeal)
			default:
				seal = chainFallbackSeal(seal, sc.Key())
			}
		}
		out = append(next, RevokedScope{machine: target, directory: "*", overflowed: true, machineFallback: true, fallbackSeal: seal})
	}
	return out
}

// mergeRetargetedPairs folds a second entry for the same (machine, directory) into the first as its alt
// target. Both targets keep matching, the literal directory still matches unless both were identity_only,
// and owner re-approval or selective removal treats each target as before.
func mergeRetargetedPairs(scopes []RevokedScope) []RevokedScope {
	out := make([]RevokedScope, 0, len(scopes))
	open := map[[2]string]int{}
	for _, sc := range scopes {
		k := [2]string{sc.machine, sc.directory}
		if i, ok := open[k]; ok && sc.hasIdentity && !sc.machineFallback && sc.alt == nil {
			out[i].alt = new(sc.primaryTarget())
			out[i].identityOnly = out[i].identityOnly && sc.identityOnly
			delete(open, k)
			continue
		}
		if sc.hasIdentity && !sc.machineFallback && sc.alt == nil {
			open[k] = len(out)
		}
		out = append(out, cloneRevokedScope(sc))
	}
	return out
}

// longestTarget returns the entry index of the target with the largest positive weight and whether it is
// the alt target, or -1 when no target has one.
func longestTarget(scopes []RevokedScope, weight func(revokedTarget, bool) int) (int, bool) {
	bestIdx, bestAlt, bestLen := -1, false, 0
	for i, sc := range scopes {
		if w := weight(sc.primaryTarget(), false); !sc.machineFallback && w > bestLen {
			bestIdx, bestAlt, bestLen = i, false, w
		}
		if sc.alt != nil {
			if w := weight(*sc.alt, true); w > bestLen {
				bestIdx, bestAlt, bestLen = i, true, w
			}
		}
	}
	return bestIdx, bestAlt
}

func (r *RevokedScope) editTarget(alt bool, edit func(*revokedTarget)) {
	if alt {
		edit(r.alt)
		return
	}
	t := r.primaryTarget()
	edit(&t)
	r.setPrimaryTarget(t)
}

func revokedScopesSize(scopes []RevokedScope) int {
	raw, err := json.Marshal(scopes)
	if err != nil {
		return 0
	}
	return len(raw)
}

func chainFallbackSeal(seal, key string) string {
	sum := sha256.Sum256([]byte("persona-fallback-seal\x00" + seal + "\x00" + key))
	return base64.RawURLEncoding.EncodeToString(sum[:16])
}

func countMachineFallbacks(scopes []RevokedScope) int {
	n := 0
	for _, sc := range scopes {
		if sc.machineFallback {
			n++
		}
	}
	return n
}

// compactAltReserve is the size of the largest compacted alt target: a repository with its physical
// directory as a digest (a path no longer than the digest stays as it is), repo_rel shrunk and its
// common_dir_hash.
var compactAltReserve = func() int {
	alt := RevokedScope{alt: &revokedTarget{resolvedCwdHash: pathDigest("/"), commonDirHash: commonDirDigest("/"), isRepo: true}}
	return revokedScopesSize([]RevokedScope{alt}) - revokedScopesSize([]RevokedScope{{}})
}()

// BuildActiveDirScopes converts active directory grants (and their saved or freshly read verified identities)
// into projected RevokedScopes for capacity reservation.
func BuildActiveDirScopes(inputs []RevokedScopeInput, read func(machine, dir string) (proto.RepositoryIdentity, bool)) []RevokedScope {
	out := make([]RevokedScope, 0, len(inputs))
	for _, in := range inputs {
		id := in.savedIdentity
		if id != nil && !ValidCapturedIdentity(*id) {
			id = nil
		}
		if id == nil && read != nil {
			if got, ok := read(in.machine, in.directory); ok && ValidCapturedIdentity(got) {
				cp := got
				id = &cp
			}
		}
		if sc, ok := NewRevokedScope(in.machine, in.directory, id); ok {
			out = append(out, sc)
		}
	}
	return out
}

// VerifyAndApplyStandingApproval re-validates every newly added directory grant's live identity against
// its previewed identity (returning errStale on drift or offline-to-revoked resolution), freezes that
// single verified coordinate map for updating revoked scopes, and enforces capacity on additions.
func VerifyAndApplyStandingApproval(
	beforeRevoked []RevokedScope,
	removed []RevokedScopeInput,
	added []RevokedScopeInput,
	active []RevokedScopeInput,
	clearRevoked bool,
	removeRevoked []RevokedScopeSelector,
	read func(machine, dir string) (proto.RepositoryIdentity, bool),
	errStale error,
) ([]RevokedScope, error) {
	addedIDs := map[[2]string]proto.RepositoryIdentity{}
	for _, g := range added {
		liveID, liveOK := read(g.machine, g.directory)
		liveOK = liveOK && ValidCapturedIdentity(liveID)
		if g.savedIdentity != nil {
			if !liveOK || !SameVerifiedIdentity(*g.savedIdentity, liveID) {
				return nil, fmt.Errorf("%w: standing authorization target %s:%s changed during approval", errStale, g.machine, g.directory)
			}
			addedIDs[[2]string{g.machine, g.directory}] = *g.savedIdentity
		} else if liveOK && MatchRevokedScopes(beforeRevoked, g.machine, []string{g.directory}, func(d string) (proto.RepositoryIdentity, bool) { return read(g.machine, d) }) != ScopeNoMatch {
			return nil, fmt.Errorf("%w: standing authorization target %s:%s resolved after offline preview", errStale, g.machine, g.directory)
		}
	}
	frozenRead := func(machine, dir string) (proto.RepositoryIdentity, bool) {
		if id, ok := addedIDs[[2]string{machine, dir}]; ok {
			return id, true
		}
		return read(machine, dir)
	}
	baseRevoked := beforeRevoked
	if clearRevoked {
		baseRevoked = nil
	} else if len(removeRevoked) > 0 {
		baseRevoked, _ = RemoveRevokedScopes(baseRevoked, removeRevoked)
	}
	return ApplyStandingRevocations(baseRevoked, removed, added, active, frozenRead)
}

// ApplyStandingRevocations updates revoked scopes for removed and added directory grants and, when grants
// are added, checks that revoking every active directory grant later still fits the bounded history.
func ApplyStandingRevocations(baseRevoked []RevokedScope, removed, added, active []RevokedScopeInput, read func(machine, dir string) (proto.RepositoryIdentity, bool)) ([]RevokedScope, error) {
	addedPairs := RevokedScopePairs(added)
	nextRevoked, reapproved := updateRevokedScopes(baseRevoked, removed, addedPairs, read)
	if len(addedPairs) > 0 {
		if err := checkRevokedScopeCapacity(baseRevoked, nextRevoked, BuildActiveDirScopes(active, read), len(addedPairs), reapproved); err != nil {
			return nil, err
		}
	}
	return nextRevoked, nil
}

// CheckRevokedScopeCapacity reserves both entry count and serialized byte budget (including compact
// repository identities and offline/retarget identity overhead) for revoking all active directory grants
// within the bounded history. Callers invoke this only when adding new directory grants, never on revocation.
func CheckRevokedScopeCapacity(revoked []RevokedScope, activeDirScopes []RevokedScope) error {
	return checkRevokedScopeCapacity(nil, revoked, activeDirScopes, 0, 0)
}

// checkRevokedScopeCapacity also lets an edit whose every added grant re-approves (clears) at least one
// existing revoked entry through when the history shrank by at least the number of added grants and
// compaction keeps it within the byte cap without a new machine-level fallback marker.
func checkRevokedScopeCapacity(beforeRevoked, revoked, activeDirScopes []RevokedScope, addedCount, reapproved int) error {
	combined := make([]RevokedScope, 0, len(revoked)+len(activeDirScopes))
	combined = append(combined, revoked...)
	combined = append(combined, activeDirScopes...)
	raw, err := json.Marshal(combined)
	if err != nil {
		return err
	}
	projectedBytes := len(raw)
	for _, sc := range activeDirScopes {
		if !sc.hasIdentity {
			// Reserve full identity overhead (resolved_cwd + repo_rel + 43B common_dir_hash + JSON keys) when offline.
			projectedBytes += 2*len(sc.directory) + 180
		} else {
			// Reserve a compacted alt target (repository or not) in case the grant is retargeted before revocation.
			projectedBytes += compactAltReserve
		}
	}
	if len(combined) <= MaxRevokedScopes && projectedBytes <= MaxRevokedScopesBytes {
		return nil
	}
	if len(combined) <= MaxRevokedScopes && addedCount > 0 && reapproved >= addedCount && len(beforeRevoked)-len(revoked) >= addedCount {
		compacted := boundRevokedScopes(combined)
		if compactRaw, cerr := json.Marshal(compacted); cerr == nil &&
			len(compactRaw) <= MaxRevokedScopesBytes &&
			countMachineFallbacks(compacted) <= countMachineFallbacks(revoked) {
			return nil
		}
	}
	return fmt.Errorf(
		"standing authorization revocation history is at capacity (%d revoked + %d active reserved, %d/%d projected bytes); reapprove an existing revoked directory, selectively clear resolved entries via remove_revoked_scopes, or pass clear_revoked_scopes: true before adding new directory authorizations",
		len(revoked), len(activeDirScopes), projectedBytes, MaxRevokedScopesBytes,
	)
}

// ScopeMatchesIdentity reports whether a verified task repository identity falls inside a verified grant identity.
func ScopeMatchesIdentity(grant, task proto.RepositoryIdentity) bool {
	if !validRepoIdentity(grant) || !validRepoIdentity(task) {
		return false
	}
	if !grant.IsRepo {
		return belowNonRootDir(grant.Cwd, task.Cwd)
	}
	if !task.IsRepo || grant.CommonDir != task.CommonDir {
		return false
	}
	return belowNonRootDir(path.Clean(task.Root+strings.TrimPrefix(grant.Cwd, grant.Root)), task.Cwd)
}

// standingDirContains reports whether the clean absolute path cwd is scope or lies under it; the
// filesystem root contains every absolute path.
func standingDirContains(scope, cwd string) bool {
	if scope == "/" {
		return strings.HasPrefix(cwd, "/")
	}
	return scope == cwd || strings.HasPrefix(cwd, scope+"/")
}

// belowNonRootDir is the containment grants and repository roots keep: the filesystem root contains only
// itself, so a grant approved by name never reaches the whole machine through a link to "/", and a path
// relative to a repository root always starts with "/".
func belowNonRootDir(scope, cwd string) bool {
	return scope == cwd || (scope != "/" && standingDirContains(scope, cwd))
}

func hasParentSegment(dir string) bool {
	return dir == ".." || strings.HasPrefix(dir, "../") || strings.Contains(dir, "/../") || strings.HasSuffix(dir, "/..")
}

// MatchRevokedScopes tests targetPaths on machine against scopes using three-state semantics:
//   - ScopeNoMatch when machine has no revoked scopes or every target path is proven disjoint;
//   - ScopeMatch when any target path matches a revoked scope (exact, physical subtree, or linked worktree);
//   - ScopeUnknown when machine has at least one revoked scope and any required target path is missing or
//     any target or scope identity cannot be verified.
func MatchRevokedScopes(scopes []RevokedScope, machine string, targetPaths []string, readIdentity func(dir string) (proto.RepositoryIdentity, bool)) ScopeMatchState {
	state, _ := MatchedRevokedScopeKeys(scopes, machine, targetPaths, readIdentity)
	return state
}

// MatchedRevokedScopeKeys performs the same three-state check as MatchRevokedScopes and additionally returns
// the deterministic scope keys of every revoked scope (and unverified target path) that matched or forced
// ScopeUnknown for targetPaths.
func MatchedRevokedScopeKeys(scopes []RevokedScope, machine string, targetPaths []string, readIdentity func(dir string) (proto.RepositoryIdentity, bool)) (ScopeMatchState, []string) {
	return MatchedRevokedScopeKeysWith(scopes, nil, machine, targetPaths, readIdentity)
}

// MatchedRevokedScopeKeysWith runs the three-state check against scopes while exempting only exact unverified
// target paths whose UnverifiedTargetKey appears in confirmed (and remains unreadable/unverified).
// Note: a confirmed ut_ path skips ScopeUnknown while unreadable, including skipping identity-less
// (offline_both) and overflowed entries; a machine-fallback marker and a revoked directory containing the
// path still need their own current keys, and literal directory matches and newly readable paths resolving
// into any revoked scope still return ScopeMatch.
func MatchedRevokedScopeKeysWith(scopes []RevokedScope, confirmed []string, machine string, targetPaths []string, readIdentity func(dir string) (proto.RepositoryIdentity, bool)) (ScopeMatchState, []string) {
	return MatchedRevokedScopeKeysWithAliases(scopes, confirmed, machine, targetPaths, nil, readIdentity)
}

// MatchedRevokedScopeKeysWithAliases performs the same check as MatchedRevokedScopeKeysWith and also checks
// optional per-path alternate unverified keys (e.g., UnverifiedWorktreeKey for engine-created checkouts).
func MatchedRevokedScopeKeysWithAliases(scopes []RevokedScope, confirmed []string, machine string, targetPaths []string, pathAliases map[string]string, readIdentity func(dir string) (proto.RepositoryIdentity, bool)) (ScopeMatchState, []string) {
	var onMachine []RevokedScope
	for _, sc := range scopes {
		if sc.machine == machine {
			onMachine = append(onMachine, sc)
		}
	}
	if len(onMachine) == 0 {
		return ScopeNoMatch, nil
	}
	if len(targetPaths) == 0 {
		targetPaths = []string{""}
	}
	type cachedID struct {
		id proto.RepositoryIdentity
		ok bool
	}
	cache := map[string]cachedID{}
	lookup := func(dir string) (proto.RepositoryIdentity, bool) {
		if c, seen := cache[dir]; seen {
			return c.id, c.ok
		}
		if readIdentity == nil {
			return proto.RepositoryIdentity{}, false
		}
		id, ok := readIdentity(dir)
		cache[dir] = cachedID{id: id, ok: ok}
		return id, ok
	}
	seenPaths := map[string]bool{}
	seenKeys := map[string]bool{}
	var matchedKeys []string
	addKeyStr := func(k string) {
		if !seenKeys[k] {
			seenKeys[k] = true
			matchedKeys = append(matchedKeys, k)
		}
	}
	addKey := func(sc RevokedScope) { addKeyStr(sc.Key()) }
	matched, unknown := false, false
	addUnverified := func(dir string) {
		pk, ak := UnverifiedTargetKey(machine, dir), pathAliases[dir]
		for _, sc := range onMachine {
			// A machine-fallback marker cannot show that the path is not one it absorbed, and a path inside a
			// revoked directory may have been confirmed before that revocation: both need their own key.
			if sc.machineFallback || scopeContainsPath(sc, dir) {
				unknown = true
				addKey(sc)
			}
		}
		if slices.Contains(confirmed, pk) || (ak != "" && slices.Contains(confirmed, ak)) {
			return
		}
		unknown = true
		addKeyStr(pk)
		if ak != "" {
			addKeyStr(ak)
		}
	}
	targetMatches := func(t revokedTarget, taskID proto.RepositoryIdentity) (hit, uncertain bool) {
		if t.covers(taskID.Cwd) {
			return true, false
		}
		if t.isRepo && taskID.IsRepo && t.commonDirHash != "" && commonDirDigest(taskID.CommonDir) == t.commonDirHash &&
			repoRelCovers(t.repoRel, strings.TrimPrefix(taskID.Cwd, taskID.Root)) {
			return true, false
		}
		// A legacy overflowed target lost its physical directory, so it cannot prove any path disjoint.
		return false, t.overflowed || (t.isRepo && !taskID.IsRepo && !taskID.NonRepoVerified)
	}
	for _, rawDir := range targetPaths {
		if rawDir == "" {
			addUnverified("")
			continue
		}
		if seenPaths[rawDir] {
			continue
		}
		seenPaths[rawDir] = true
		if !path.IsAbs(rawDir) || strings.Contains(rawDir, "\\") {
			addUnverified(rawDir)
			continue
		}
		if !hasParentSegment(rawDir) {
			cleaned := path.Clean(rawDir)
			for _, sc := range onMachine {
				if !sc.identityOnly && !sc.machineFallback && (rawDir == sc.directory || cleaned == sc.directory) {
					matched = true
					addKey(sc)
				}
			}
		}
		taskID, taskOK := lookup(rawDir)
		if !taskOK || !validRepoIdentity(taskID) {
			addUnverified(rawDir)
			continue
		}
		for _, sc := range onMachine {
			if sc.machineFallback || !sc.validSnapshot() {
				// Machine-level fallback marker or unresolved snapshot cannot prove disjointness: require owner check.
				unknown = true
				addKey(sc)
				continue
			}
			hit, uncertain := targetMatches(sc.primaryTarget(), taskID)
			if !hit && sc.alt != nil {
				altHit, altUncertain := targetMatches(*sc.alt, taskID)
				hit = altHit
				uncertain = uncertain || altUncertain
			}
			if hit {
				matched = true
				addKey(sc)
				continue
			}
			if uncertain {
				unknown = true
				addKey(sc)
			}
		}
	}
	if matched {
		return ScopeMatch, matchedKeys
	}
	if unknown {
		return ScopeUnknown, matchedKeys
	}
	return ScopeNoMatch, nil
}

// scopeContainsPath reports whether the absolute path dir lies, as a string, inside sc's literal directory
// (unless identity_only) or inside one of its physical directories.
func scopeContainsPath(sc RevokedScope, dir string) bool {
	if !path.IsAbs(dir) || sc.machineFallback {
		return false
	}
	if !sc.identityOnly && standingDirContains(sc.directory, path.Clean(dir)) {
		return true
	}
	return sc.primaryTarget().covers(dir) || (sc.alt != nil && sc.alt.covers(dir))
}

// ValidStandingDirectory reports whether dir is a specific absolute directory without wildcards.
func ValidStandingDirectory(dir string) bool {
	return path.IsAbs(dir) && dir == path.Clean(dir) && dir != "/" &&
		strings.Count(dir, "/") >= 2 && !strings.ContainsAny(dir, "*?[]{}\\\n\r\x00")
}

// CheckStandingGrantFields validates the machine/directory scope (when not a message grant) and the shared
// actions, conditions, quote and source fields of a standing authorization.
func CheckStandingGrantFields(isMessage bool, machineID, directory string, actions, conditions []string, quote, source string) error {
	if !isMessage {
		if machineID == "" || strings.TrimSpace(machineID) != machineID ||
			len(machineID) > 200 || strings.ContainsAny(machineID, "*?/\\\n\r\x00") {
			return errors.New("machine_id must name one computer")
		}
		if !ValidStandingDirectory(directory) || len(directory) > 2000 {
			return errors.New("directory must be a specific absolute directory without wildcards")
		}
	}
	if len(actions) == 0 || len(actions) > 7 {
		return errors.New("actions must contain one or more supported actions")
	}
	seen := map[string]bool{}
	for _, action := range actions {
		if !slices.Contains([]string{"merge", "push", "deploy-test", "deploy-production", "send", "delete", "spend"}, action) || seen[action] {
			return fmt.Errorf("unsupported or duplicate action %q", action)
		}
		seen[action] = true
	}
	if len(conditions) > 20 {
		return errors.New("at most 20 conditions are allowed")
	}
	for _, condition := range conditions {
		if strings.TrimSpace(condition) == "" || utf8.RuneCountInString(condition) > 1000 {
			return errors.New("conditions must contain 1–1000 characters")
		}
	}
	if strings.TrimSpace(quote) == "" || utf8.RuneCountInString(quote) > 4000 ||
		strings.TrimSpace(source) == "" || utf8.RuneCountInString(source) > 1000 {
		return errors.New("quote (1–4000 characters) and source (1–1000 characters) are required")
	}
	return nil
}

// StandingGrantDecisionClass folds one newly added or modified standing authorization into class.
func StandingGrantDecisionClass(class proto.DecisionClass, isMessage, reversible bool, actions []string) proto.DecisionClass {
	if isMessage {
		class = proto.HigherDecisionClass(class, proto.DecisionOutward)
	}
	if !reversible {
		class = proto.HigherDecisionClass(class, proto.DecisionIrreversible)
	}
	for _, act := range actions {
		if c := proto.ConnectorVerbDecisionClass(connector.WriteVerb(act)); c.Valid() {
			class = proto.HigherDecisionClass(class, c)
		} else if c := proto.ConnectorVerbDecisionClass(act); c.Valid() {
			class = proto.HigherDecisionClass(class, c)
		}
	}
	return class
}
