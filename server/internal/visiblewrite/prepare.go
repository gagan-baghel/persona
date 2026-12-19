package visiblewrite

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/entityref"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/voicelint"
)

type prepareConfig struct {
	argsJSON       []byte
	deltaText      string
	deltaSegments  []string
	handlePrefixes []string
	autolinks      []string
	humanRefs      []string
	entityRefs     []entityref.Ref
	handoff        entityref.HandoffPayload
	hasHandoff     bool
}

// PrepareOption configures PrepareVisibleWrite without exposing an exported option struct.
type PrepareOption func(*prepareConfig)

// WithArgsJSON supplies raw tool arguments JSON from which visible text fields are extracted
// according to policy.VisibleTextFields().
func WithArgsJSON(raw []byte) PrepareOption {
	return func(c *prepareConfig) {
		c.argsJSON = raw
	}
}

// WithDeltaText supplies a pre-extracted visible delta string (for example a CLI diff or composed draft).
func WithDeltaText(text string) PrepareOption {
	return func(c *prepareConfig) {
		c.deltaText = text
	}
}

// WithDeltaSegments supplies multiple pre-extracted visible delta segments.
func WithDeltaSegments(segments []string) PrepareOption {
	return func(c *prepareConfig) {
		if len(segments) > 0 {
			c.deltaSegments = append(c.deltaSegments, segments...)
		}
	}
}

// WithHandlePrefixes supplies connector-registered opaque handle prefixes (for example "ch_" or "usr_").
func WithHandlePrefixes(prefixes []string) PrepareOption {
	return func(c *prepareConfig) {
		if len(prefixes) > 0 {
			c.handlePrefixes = append(c.handlePrefixes, prefixes...)
		}
	}
}

// WithAutolinks supplies destination-platform autolink prefixes exempted in addition to policy defaults.
func WithAutolinks(prefixes []string) PrepareOption {
	return func(c *prepareConfig) {
		if len(prefixes) > 0 {
			c.autolinks = append(c.autolinks, prefixes...)
		}
	}
}

// WithHumanRefs supplies identifiers or handles originating from the current human prompt or thread
// so echoing them back is exempted.
func WithHumanRefs(refs []string) PrepareOption {
	return func(c *prepareConfig) {
		if len(refs) > 0 {
			c.humanRefs = append(c.humanRefs, refs...)
		}
	}
}

// WithEntityRefs supplies structured entityref.Ref items whose internal_key machine IDs are checked
// against the visible write text for anonymous internal-key leak counting.
func WithEntityRefs(refs []entityref.Ref) PrepareOption {
	return func(c *prepareConfig) {
		if len(refs) > 0 {
			c.entityRefs = append(c.entityRefs, refs...)
		}
	}
}

// WithHandoffPayload supplies a two-layer entityref.HandoffPayload whose structured refs are checked
// against the visible write text (or against its own summary when no separate write text is given)
// for anonymous internal-key leak counting.
func WithHandoffPayload(payload entityref.HandoffPayload) PrepareOption {
	return func(c *prepareConfig) {
		c.handoff = payload
		c.hasHandoff = true
	}
}

// Result is the strictly Layer 1, observation-only outcome of PrepareVisibleWrite.
// It carries only anonymous observation counts and never stores raw matched identifiers or prose.
type Result struct {
	checked              bool
	audience             Audience
	observations         []proto.VoiceLintObservation
	internalKeyLeakCount int
}

// Checked reports whether the write crossed the human-external observation boundary.
func (r Result) Checked() bool { return r.checked }

// Audience returns the policy audience evaluated for this write.
func (r Result) Audience() Audience { return r.audience }

// Observations returns a defensive copy of the anonymous, code-sorted VoiceLintObservation counts.
func (r Result) Observations() []proto.VoiceLintObservation {
	return slices.Clone(r.observations)
}

// InternalKeyLeakCount returns the anonymous count of distinct entityref internal_key values
// detected in human-visible text.
func (r Result) InternalKeyLeakCount() int { return r.internalKeyLeakCount }

// HasFindings reports whether any entity-ID observation or internal-key leak was recorded.
func (r Result) HasFindings() bool {
	return len(r.observations) > 0 || r.internalKeyLeakCount > 0
}

// PrepareVisibleWrite evaluates a write against Persona's unified Layer 1 observation-only boundary.
// It is strictly fail-open, performs zero payload mutation, and triggers zero UI:
//   - Non-human_external policies return immediately with Checked() == false.
//   - Human-external policies extract visible prose deltas from arguments and/or explicit deltas,
//     convert HTML/XML fragments via ExtractVisibleText, close any unclosed fenced code blocks per
//     segment before joining, run voicelint.ScanEntityIDs with merged autolinks/handle prefixes/human
//     refs, and count any entityref internal-key leaks anonymously.
func PrepareVisibleWrite(policy ToolPolicy, opts ...PrepareOption) Result {
	if !policy.Audience().IsHumanExternal() {
		return Result{
			checked:  false,
			audience: policy.Audience(),
		}
	}
	var cfg prepareConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	var visibleParts []string
	appendVisible := func(raw string, format ContentFormat) {
		if strings.TrimSpace(raw) == "" {
			return
		}
		extracted := ExtractVisibleText(raw, format)
		if strings.TrimSpace(extracted) != "" {
			visibleParts = append(visibleParts, closeUnclosedFence(extracted))
		}
	}

	for _, seg := range cfg.deltaSegments {
		appendVisible(seg, policy.Format())
	}
	if cfg.deltaText != "" {
		appendVisible(cfg.deltaText, policy.Format())
	}
	if len(cfg.argsJSON) > 0 {
		fields := policy.VisibleTextFields()
		if len(fields) == 0 {
			fields = fallbackVisibleTextFields
		}
		for _, entry := range extractFieldEntries(cfg.argsJSON, fields) {
			appendVisible(entry.value, formatForField(policy.Format(), entry.path))
		}
	}

	combinedVisible := strings.Join(visibleParts, "\n\n")
	var obs []proto.VoiceLintObservation
	if combinedVisible != "" {
		autolinks := mergeStrings(policy.DefaultAutolinks(), cfg.autolinks)
		var scanOpts []voicelint.EntityOption
		if len(autolinks) > 0 {
			scanOpts = append(scanOpts, voicelint.WithAutolinks(autolinks))
		}
		if len(cfg.handlePrefixes) > 0 {
			scanOpts = append(scanOpts, voicelint.WithHandlePrefixes(cfg.handlePrefixes))
		}
		if len(cfg.humanRefs) > 0 {
			scanOpts = append(scanOpts, voicelint.WithHumanRefs(cfg.humanRefs))
		}
		obs = voicelint.ScanEntityIDs(combinedVisible, scanOpts...)
	}

	leakCount := countInternalKeyLeaks(combinedVisible, cfg)

	return Result{
		checked:              true,
		audience:             policy.Audience(),
		observations:         obs,
		internalKeyLeakCount: leakCount,
	}
}

func formatForField(policyFmt ContentFormat, fieldPath string) ContentFormat {
	leaf := fieldLeafName(fieldPath)
	// Explicit plain-text metadata headers (subject/title) stay plain even when a tool's body uses HTML/XML.
	switch leaf {
	case "subject", "title":
		return FormatPlain
	}
	if policyFmt == FormatHTML || policyFmt == FormatXMLFragment {
		return policyFmt
	}
	switch leaf {
	case "html":
		return FormatHTML
	case "xml":
		return FormatXMLFragment
	default:
		return policyFmt
	}
}

// closeUnclosedFence ensures an unclosed CommonMark fenced code block in one extracted field
// cannot swallow subsequent joined fields (for example mail_send text -> html).
func closeUnclosedFence(s string) string {
	norm := strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	inFence := false
	var fenceChar byte
	fenceLen := 0
	for _, line := range strings.Split(norm, "\n") {
		trimmed := strings.TrimLeft(line, " \t")
		if !inFence {
			if len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
				ch := trimmed[0]
				run := 0
				for run < len(trimmed) && trimmed[run] == ch {
					run++
				}
				if ch == '`' && strings.ContainsRune(trimmed[run:], '`') {
					continue
				}
				inFence = true
				fenceChar = ch
				fenceLen = run
			}
			continue
		}
		if len(trimmed) >= fenceLen && trimmed[0] == fenceChar {
			run := 0
			for run < len(trimmed) && trimmed[run] == fenceChar {
				run++
			}
			if run >= fenceLen && strings.TrimSpace(trimmed[run:]) == "" {
				inFence = false
				fenceChar = 0
				fenceLen = 0
			}
		}
	}
	if !inFence {
		return s
	}
	return s + "\n" + strings.Repeat(string(fenceChar), fenceLen)
}

func mergeStrings(a, b []string) []string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	merged := make([]string, 0, len(a)+len(b))
	merged = append(merged, a...)
	merged = append(merged, b...)
	return cleanUniqueStrings(merged)
}

func countInternalKeyLeaks(combinedVisible string, cfg prepareConfig) int {
	var allRefs []entityref.Ref
	for _, r := range cfg.entityRefs {
		if r.Valid() {
			allRefs = append(allRefs, r)
		}
	}
	if cfg.hasHandoff && cfg.handoff.Valid() {
		for _, r := range cfg.handoff.Refs() {
			if r.Valid() {
				allRefs = append(allRefs, r)
			}
		}
	}

	leakedKeys := map[string]struct{}{}
	if combinedVisible != "" {
		// When outgoing visible text is present, evaluate leaks strictly against that outgoing text
		// so a clean outgoing message is never polluted by a dirty upstream handoff summary.
		if len(allRefs) > 0 {
			if h, err := entityref.NewHandoff(combinedVisible, allRefs); err == nil {
				for _, r := range h.ValidateNoInternalKeyLeak() {
					leakedKeys[r.MachineKey()] = struct{}{}
				}
			} else {
				// Fail-open fallback if caller supplied refs with colliding aliases.
				for _, r := range allRefs {
					if single, singleErr := entityref.NewHandoff(combinedVisible, []entityref.Ref{r}); singleErr == nil {
						for _, leaked := range single.ValidateNoInternalKeyLeak() {
							leakedKeys[leaked.MachineKey()] = struct{}{}
						}
					}
				}
			}
		}
		return len(leakedKeys)
	}

	if cfg.hasHandoff && cfg.handoff.Valid() {
		for _, r := range cfg.handoff.ValidateNoInternalKeyLeak() {
			leakedKeys[r.MachineKey()] = struct{}{}
		}
	}
	return len(leakedKeys)
}
