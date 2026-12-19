package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// TrustHome is a machine's home directory as its node names it and as symlinks resolve.
type TrustHome struct {
	home, real string
}

// NewTrustHome constructs a TrustHome value.
func NewTrustHome(home, real string) TrustHome {
	return TrustHome{home: home, real: real}
}

// TrustDevice describes a device resolved from the current inventory for tasks.trust validation.
type TrustDevice struct {
	known    bool
	id, name string
	home     TrustHome
}

// NewTrustDevice constructs a TrustDevice value.
func NewTrustDevice(known bool, id, name string, home TrustHome) TrustDevice {
	return TrustDevice{known: known, id: id, name: name, home: home}
}

// TrustStep holds one validated tasks.trust add or remove evaluation.
type TrustStep struct {
	changed     bool
	noopSummary string
	action      string
	access      string
	machineName string
	dir         string
	addedKey    string
	removedKeys []string
	value       json.RawMessage
}

func (s TrustStep) Changed() bool          { return s.changed }
func (s TrustStep) NoopSummary() string    { return s.noopSummary }
func (s TrustStep) Action() string         { return s.action }
func (s TrustStep) Access() string         { return s.access }
func (s TrustStep) MachineName() string    { return s.machineName }
func (s TrustStep) Dir() string            { return s.dir }
func (s TrustStep) AddedKey() string       { return s.addedKey }
func (s TrustStep) RemovedKeys() []string  { return slices.Clone(s.removedKeys) }
func (s TrustStep) Value() json.RawMessage { return s.value }

// CardText renders the approval card line for this trust step in l.
func (s TrustStep) CardText(l i18n.Lang) string {
	return i18n.T(l, "assistant-settings_tool.change_task_trust_"+s.action+"_"+s.access,
		i18n.Args{"machine": s.machineName, "directory": s.dir})
}

// AppliedText renders the post-apply confirmation message for this trust step.
func (s TrustStep) AppliedText() string {
	if s.action == "add" {
		verb := map[string]string{"edit": "change", "read": "read"}[s.access]
		return fmt.Sprintf("Remembered: tasks that %s files on %s in %s and every directory under it start without asking.",
			verb, s.machineName, s.dir)
	}
	return fmt.Sprintf("Forgotten: %s tasks on %s in %s wait for Start again (unless another entry holds them).",
		s.access, s.machineName, s.dir)
}

// Digest returns a deterministic fingerprint for this trust step.
func (s TrustStep) Digest() string {
	if s.action == "add" {
		return ProposalDigest("tasks.trust", "add", "", s.addedKey)
	}
	keys := slices.Clone(s.removedKeys)
	slices.Sort(keys)
	return ProposalDigest("tasks.trust", "remove", strings.Join(keys, "\n"), "")
}

type trustSettingInput struct {
	Machine   string `json:"machine"`
	Directory string `json:"directory"`
	Access    string `json:"access"`
}

// ParseTrustSettingValue decodes and validates the JSON payload for tasks.trust add/remove.
func ParseTrustSettingValue(raw json.RawMessage) (machine, directory, access string, err error) {
	var v trustSettingInput
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", "", "", errors.New(`value must be {"machine", "directory", "access"}`)
	}
	switch access = strings.TrimSpace(v.Access); access {
	case "":
		access = "edit"
	case "edit", "read":
	default:
		return "", "", "", errors.New(`access must be "edit" or "read"`)
	}
	return strings.TrimSpace(v.Machine), strings.TrimSpace(v.Directory), access, nil
}

// TrustDir normalizes dir as remembered kinds compare it on a machine with home h; "" when it is neither
// an absolute POSIX directory nor a Windows drive-letter directory.
func TrustDir(dir string, h TrustHome) string {
	dir = proto.ExpandHome(strings.TrimSpace(dir), h.home)
	if isWindowsDrivePath(dir) {
		dir = proto.NodeClean(dir)
		if !isWindowsDrivePath(h.home) || !isWindowsDrivePath(h.real) {
			return dir
		}
		real, home := proto.NodeClean(h.real), proto.NodeClean(h.home)
		if strings.EqualFold(real, home) {
			return dir
		}
		if strings.EqualFold(dir, real) {
			return home
		}
		realPrefix := strings.TrimSuffix(real, `\`) + `\`
		if len(dir) > len(realPrefix) && strings.EqualFold(dir[:len(realPrefix)], realPrefix) {
			return proto.NodeJoin(home, dir[len(realPrefix):])
		}
		return dir
	}
	if !path.IsAbs(dir) || strings.Contains(dir, "\\") {
		return ""
	}
	dir = path.Clean(dir)
	for _, home := range []string{h.home, h.real} {
		if home == "" || !path.IsAbs(home) {
			return dir
		}
	}
	real, home := path.Clean(h.real), path.Clean(h.home)
	if real == home {
		return dir
	}
	if dir == real {
		return home
	}
	if rest, ok := strings.CutPrefix(dir, real+"/"); ok {
		return path.Join(home, rest)
	}
	return dir
}

// TrustTreeDir reports whether dir (as TrustDir writes it) is narrow enough to cover its directory tree:
// never "/", a directory right under it ("/home", "/Users", "C:\Users"), or the machine's home.
func TrustTreeDir(dir string, h TrustHome) bool {
	if !validTrustDir(dir) {
		return false
	}
	for _, home := range []string{h.home, h.real} {
		if home != "" && (isWindowsDrivePath(home) || path.IsAbs(home)) && trustSettingDirEqual(TrustDir(home, h), dir) {
			return false
		}
	}
	return true
}

func validTrustDir(dir string) bool {
	if isWindowsDrivePath(dir) {
		return dir == proto.NodeClean(dir) && len(dir) > 3 &&
			strings.Count(dir, `\`) >= 2 && !strings.ContainsAny(dir, "*?[]{}/\n\r\x00")
	}
	return path.IsAbs(dir) && dir == path.Clean(dir) && dir != "/" &&
		strings.Count(dir, "/") >= 2 && !strings.ContainsAny(dir, "*?[]{}\\\n\r\x00")
}

// SplitTrustKey splits a tasks.trust key into machine, directory, and access ("read" or "edit").
func SplitTrustKey(key string) (machine, dir, mode string, ok bool) {
	parts := strings.Split(key, "|")
	if len(parts) != 3 || (parts[2] != "read" && parts[2] != "edit") {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}

// TrustCovers reports whether have covers key (exact match or an ancestor tree on the same machine and access).
func TrustCovers(have map[string]bool, homes map[string]TrustHome, key string) bool {
	if have[key] {
		return true
	}
	machine, dir, mode, ok := SplitTrustKey(key)
	if !ok {
		return false
	}
	h := homes[machine]
	want := TrustDir(dir, h)
	if want == "" {
		return false
	}
	for k := range have {
		m, d, md, ok := SplitTrustKey(k)
		if !ok || m != machine || md != mode {
			continue
		}
		got := TrustDir(d, h)
		if got == "" {
			continue
		}
		if trustSettingDirEqual(got, want) || TrustTreeDir(got, h) && trustDirWithin(want, got) {
			return true
		}
	}
	return false
}

// EvaluateTrustChange validates and simulates one tasks.trust add or remove against working.
// When initial is non-nil (batch mode), removing an offline entry already removed earlier in the
// same batch is treated as an idempotent no-op rather than an error.
func EvaluateTrustChange(
	initial, working map[string]bool,
	homes map[string]TrustHome,
	action string,
	raw json.RawMessage,
	lookupDevice func(query string) TrustDevice,
	knownMachines func() string,
) (TrustStep, error) {
	if action != "add" && action != "remove" {
		return TrustStep{}, fmt.Errorf("tasks.trust does not take %q (it takes get, add, remove)", action)
	}
	machine, rawDir, access, err := ParseTrustSettingValue(raw)
	if err != nil {
		return TrustStep{}, err
	}
	var dev TrustDevice
	if machine != "" && lookupDevice != nil {
		dev = lookupDevice(machine)
	}
	if action == "add" {
		if !dev.known {
			return TrustStep{}, fmt.Errorf("unknown machine %q (machines: %s)", machine, knownMachines())
		}
		dir := TrustDir(rawDir, dev.home)
		if dir == "" {
			return TrustStep{}, fmt.Errorf("directory %q must be an absolute path or start with ~/", rawDir)
		}
		if !TrustTreeDir(dir, dev.home) {
			return TrustStep{}, fmt.Errorf("%s is too broad: name a project's folder, not /, a directory right under it or the home", dir)
		}
		name := dev.name
		if name == "" || name == dev.id {
			name = ShortApprovalID(dev.id)
		}
		key := dev.id + "|" + dir + "|" + access
		if TrustCovers(working, homes, key) {
			return TrustStep{noopSummary: fmt.Sprintf("Already remembered: %s tasks on %s in %s start without asking.", access, name, dir)}, nil
		}
		working[key] = true
		return TrustStep{
			changed:     true,
			action:      "add",
			access:      access,
			machineName: name,
			dir:         dir,
			addedKey:    key,
			value:       raw,
		}, nil
	}

	normKnown := func(d string) string { return TrustDir(d, dev.home) }
	name, dir, match, err := ResolveTrustRemove(working, dev.known, dev.id, dev.name, normKnown, machine, rawDir, access, knownMachines())
	if err != nil {
		if initial != nil {
			initName, initDir, initMatch, initErr := ResolveTrustRemove(initial, dev.known, dev.id, dev.name, normKnown, machine, rawDir, access, knownMachines())
			if initErr == nil && initMatch != nil {
				return TrustStep{noopSummary: fmt.Sprintf("Already removed earlier in this batch: %s entry on %s for %s.", access, initName, initDir)}, nil
			}
		}
		return TrustStep{}, err
	}
	if match == nil {
		return TrustStep{noopSummary: fmt.Sprintf("Not remembered: no %s entry on %s for %s (get lists them).", access, name, dir)}, nil
	}
	var removed []string
	for k := range working {
		if match(k) {
			removed = append(removed, k)
		}
	}
	slices.Sort(removed)
	for _, k := range removed {
		delete(working, k)
	}
	if id, _, _, ok := SplitTrustKey(removed[0]); ok && name == id {
		name = ShortApprovalID(id)
	}
	return TrustStep{
		changed:     true,
		action:      "remove",
		access:      access,
		machineName: name,
		dir:         dir,
		removedKeys: removed,
		value:       raw,
	}, nil
}

// EffectiveIn reports whether this step reflects a genuine net state change between initial and working.
func (s TrustStep) EffectiveIn(initial, working map[string]bool) bool {
	if !s.changed || maps.Equal(initial, working) {
		return false
	}
	if s.action == "add" {
		return !initial[s.addedKey] && working[s.addedKey]
	}
	return slices.ContainsFunc(s.removedKeys, func(k string) bool { return initial[k] && !working[k] })
}

// PruneCancelledTrustSteps drops trust steps that cancelled out against each other within the same batch
// so every kept step reflects a genuine net change from initial to working.
func PruneCancelledTrustSteps(initial, working map[string]bool, steps []TrustStep) []TrustStep {
	if maps.Equal(initial, working) {
		return nil
	}
	kept := make([]TrustStep, 0, len(steps))
	for _, step := range steps {
		if step.EffectiveIn(initial, working) {
			kept = append(kept, step)
		}
	}
	return kept
}

// TrustDigest fingerprints the complete initial -> working transition for tasks.trust.
func TrustDigest(initial, working map[string]bool) string {
	initKeys := make([]string, 0, len(initial))
	for k := range initial {
		initKeys = append(initKeys, k)
	}
	workKeys := make([]string, 0, len(working))
	for k := range working {
		workKeys = append(workKeys, k)
	}
	slices.Sort(initKeys)
	slices.Sort(workKeys)
	return ProposalDigest("tasks.trust", "batch", strings.Join(initKeys, "\n"), strings.Join(workKeys, "\n"))
}

// NormalizeOfflineTrustDir lexically normalizes a POSIX absolute path, Windows drive path, or ~/... path
// without requiring a live machine's Home directory.
func NormalizeOfflineTrustDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	if isWindowsDrivePath(dir) {
		return proto.NodeClean(dir)
	}
	if dir == "~" {
		return "~"
	}
	if strings.HasPrefix(dir, "~/") && !strings.Contains(dir, "\\") {
		cleaned := path.Clean(dir)
		if cleaned == "~" || strings.HasPrefix(cleaned, "~/") {
			return cleaned
		}
		return ""
	}
	if !path.IsAbs(dir) || strings.Contains(dir, "\\") {
		return ""
	}
	return path.Clean(dir)
}

// ResolveStoredTrustMachine matches query against machine IDs present in tasks.trust,
// preferring an exact ID match and falling back to a unique case-insensitive match.
func ResolveStoredTrustMachine(have map[string]bool, query string) (string, bool, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return "", false, nil
	}
	var ciMatches []string
	seen := map[string]bool{}
	for k := range have {
		km, _, _, ok := SplitTrustKey(k)
		if !ok {
			continue
		}
		if km == query {
			return km, true, nil
		}
		if strings.EqualFold(km, query) && !seen[km] {
			seen[km] = true
			ciMatches = append(ciMatches, km)
		}
	}
	switch len(ciMatches) {
	case 0:
		return "", false, nil
	case 1:
		return ciMatches[0], true, nil
	default:
		slices.Sort(ciMatches)
		return "", false, fmt.Errorf("ambiguous offline machine %q in tasks.trust (matches: %s); specify exact casing",
			query, strings.Join(ciMatches, ", "))
	}
}

// FormatTrustList renders the remembered tasks.trust entries for persona_settings get.
func FormatTrustList(have map[string]bool, coversTree func(machine, dir string) bool) string {
	if len(have) == 0 {
		return "No kind of task is remembered: every task that changes files waits for Start on its plan card."
	}
	keys := make([]string, 0, len(have))
	for k := range have {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var b strings.Builder
	b.WriteString("Tasks that start without asking (machine, directory, access):\n")
	for _, k := range keys {
		machine, dir, mode, ok := SplitTrustKey(k)
		if !ok {
			fmt.Fprintf(&b, "- %q: only a task whose machine|directory|access is exactly this\n", k)
			continue
		}
		scope := "and every directory under it"
		if !coversTree(machine, dir) {
			scope = "only this exact directory"
		}
		fmt.Fprintf(&b, "- %s %s (%s), %s\n", machine, dir, scope, mode)
	}
	return strings.TrimRight(b.String(), "\n")
}

// ResolveTrustRemove resolves a tasks.trust remove request against either a known machine from the
// current device inventory or a residual machine present in tasks.trust.
func ResolveTrustRemove(
	have map[string]bool,
	known bool,
	knownID, knownName string,
	normalizeKnown func(string) string,
	machine, rawDir, access, knownMachines string,
) (name, dir string, match func(string) bool, err error) {
	if !known {
		return MatchOfflineTrustRemove(have, machine, rawDir, access, knownMachines)
	}
	name = knownName
	if name == "" {
		name = knownID
	}
	dir, match, err = MatchKnownTrustRemove(have, knownID, rawDir, access, normalizeKnown)
	if err != nil || match != nil {
		return name, dir, match, err
	}
	if knownID != machine {
		if tid, ok, rerr := ResolveStoredTrustMachine(have, machine); rerr == nil && ok && tid != knownID {
			return MatchOfflineTrustRemove(have, machine, rawDir, access, knownMachines)
		}
	}
	return name, dir, nil, nil
}

// MatchKnownTrustRemove builds a removal matcher for a machine present in the current device inventory.
// When no entry matches, match is nil and err is nil so callers can report "Not remembered".
func MatchKnownTrustRemove(have map[string]bool, machineID, rawDir, access string, normalize func(string) string) (string, func(string) bool, error) {
	norm := func(d string) string {
		if normalize != nil {
			if out := normalize(d); out != "" {
				return out
			}
		}
		return NormalizeOfflineTrustDir(d)
	}
	dir := norm(rawDir)
	match, displayDir := buildTrustRemoveMatcher(machineID, rawDir, dir, access, norm)
	n := countTrustMatches(have, match)
	if dir == "" && n == 0 {
		return "", nil, fmt.Errorf("directory %q must be an absolute path or start with ~/", rawDir)
	}
	if n == 0 {
		return displayDir, nil, nil
	}
	return displayDir, match, nil
}

// MatchOfflineTrustRemove resolves and builds an exact-entry removal matcher for an offline or
// decommissioned machine that is no longer in the current device inventory.
func MatchOfflineTrustRemove(have map[string]bool, machine, rawDir, access, knownMachines string) (string, string, func(string) bool, error) {
	targetID, found, err := ResolveStoredTrustMachine(have, machine)
	if err != nil {
		return "", "", nil, err
	}
	if !found {
		return "", "", nil, fmt.Errorf("unknown machine %q: no remembered tasks.trust entry for it (machines: %s)", machine, knownMachines)
	}
	dir := NormalizeOfflineTrustDir(rawDir)
	match, displayDir := buildTrustRemoveMatcher(targetID, rawDir, dir, access, NormalizeOfflineTrustDir)
	n := countTrustMatches(have, match)
	if dir == "" && n == 0 {
		return "", "", nil, fmt.Errorf("directory %q must be an absolute path or start with ~/", rawDir)
	}
	if n == 0 {
		return "", "", nil, fmt.Errorf("no remembered %s entry on %s for %s (get lists them)", access, targetID, displayDir)
	}
	return targetID, displayDir, match, nil
}

func buildTrustRemoveMatcher(machineID, rawDir, normDir, access string, norm func(string) string) (func(string) bool, string) {
	if normDir != "" {
		return func(k string) bool {
			km, kd, md, ok := SplitTrustKey(k)
			if !ok || km != machineID || md != access {
				return false
			}
			kdNorm := norm(kd)
			return kdNorm != "" && trustSettingDirEqual(kdNorm, normDir)
		}, normDir
	}
	if rawDir == "" {
		return nil, ""
	}
	return func(k string) bool {
		km, kd, md, ok := SplitTrustKey(k)
		return ok && km == machineID && md == access && kd == rawDir
	}, rawDir
}

func countTrustMatches(have map[string]bool, match func(string) bool) int {
	if match == nil {
		return 0
	}
	n := 0
	for k := range have {
		if match(k) {
			n++
		}
	}
	return n
}

func isWindowsDrivePath(p string) bool {
	if len(p) < 3 || p[1] != ':' || (p[2] != '\\' && p[2] != '/') {
		return false
	}
	c := p[0] | 0x20
	return 'a' <= c && c <= 'z'
}

func trustSettingDirEqual(a, b string) bool {
	if isWindowsDrivePath(a) || isWindowsDrivePath(b) {
		return isWindowsDrivePath(a) && isWindowsDrivePath(b) && strings.EqualFold(a, b)
	}
	return a == b
}

func trustDirWithin(want, got string) bool {
	if isWindowsDrivePath(got) || isWindowsDrivePath(want) {
		if !isWindowsDrivePath(got) || !isWindowsDrivePath(want) {
			return false
		}
		prefix := strings.TrimSuffix(got, `\`) + `\`
		return len(want) > len(prefix) && strings.EqualFold(want[:len(prefix)], prefix)
	}
	return strings.HasPrefix(want, got+"/")
}
