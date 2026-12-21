package cardburst

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/ownercard"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/shellcmd"
)

const maxSampleRunes = 160

// Eligible reports whether ix participates in per-scope burst coalescing and circuit breaking.
// Manager-owned exact proposals, one-time continuation grants, secret handoffs, display mirrors,
// and interactions without a session scope are excluded so their dedicated flows stay intact.
func Eligible(ix proto.Interaction) bool {
	if strings.TrimSpace(ix.SessionID) == "" {
		return false
	}
	if ix.OwnerProposal || ix.ApprovalBatchID != "" || ix.ContinueApprovalID != "" ||
		ix.ToolName == proto.SecretHandoffTool || ix.MirrorOf != "" {
		return false
	}
	switch ix.Kind {
	case proto.IxPermission, proto.IxQuestion, proto.IxPlan, proto.IxScreen, proto.IxElicitation:
		return true
	default:
		return false
	}
}

// Pattern computes a deterministic, risk-preserving pattern fingerprint, a concise human-readable
// pattern label, and a bounded single-line sample for ix.
//
// Dynamic argument values (URLs, file paths, numbers, UUIDs, hashes, arbitrary payloads) are normalized
// into placeholders while preserving interaction kind, gate/risk class (DecisionClass, OutwardWrite,
// Secret/Fields/Elicitation, Private, GatedCommand risk/script, owner-only approval status), tool
// identity, command verbs, and mutating/method flags so distinct or higher-risk operations are never
// conflated.
func Pattern(ix proto.Interaction) (fingerprint, label, sample string) {
	gatePrefix := riskGateKey(ix)
	var semantic string
	switch ix.Kind {
	case proto.IxPermission:
		semantic, label, sample = permissionPattern(ix)
	case proto.IxQuestion:
		semantic, label, sample = questionPattern(ix)
	case proto.IxPlan:
		semantic, label, sample = planPattern(ix)
	case proto.IxScreen:
		semantic, label, sample = screenPattern(ix)
	case proto.IxElicitation:
		semantic, label, sample = elicitationPattern(ix)
	default:
		semantic = "other:" + strings.TrimSpace(ix.ToolName)
		label = ix.Kind
		sample = clipOneLine(ix.Summary, maxSampleRunes)
	}
	raw := gatePrefix + "|" + semantic
	sum := sha256.Sum256([]byte(raw))
	fingerprint = ix.Kind + ":" + hex.EncodeToString(sum[:12])
	return fingerprint, label, sample
}

func riskGateKey(ix proto.Interaction) string {
	var b strings.Builder
	b.WriteString("k=")
	b.WriteString(ix.Kind)
	b.WriteString("|dc=")
	if ix.DecisionClass.Valid() {
		b.WriteString(string(ix.DecisionClass))
	} else {
		b.WriteString("none")
	}
	b.WriteString("|ow=")
	b.WriteString(boolBit(ix.OutwardWrite))
	b.WriteString("|sec=")
	b.WriteString(boolBit(ix.Secret || len(ix.Fields) > 0 || ix.Elicitation != nil))
	b.WriteString("|priv=")
	b.WriteString(boolBit(ix.Private))
	b.WriteString("|gr=")
	if ix.GatedCommand != nil && ix.GatedCommand.Risk != "" {
		b.WriteString(string(ix.GatedCommand.Risk))
	} else {
		b.WriteString("none")
	}
	b.WriteString("|gs=")
	b.WriteString(boolBit(ix.GatedCommand != nil && ix.GatedCommand.Script))
	b.WriteString("|od=")
	b.WriteString(boolBit(ownerDecides(ix)))
	return b.String()
}

func boolBit(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func permissionPattern(ix proto.Interaction) (semantic, label, sample string) {
	tool := strings.TrimSpace(ix.ToolName)
	if ix.MCPServerName != "" {
		tool = "mcp:" + strings.TrimSpace(ix.MCPServerName) + "/" + tool
	}
	cmd := extractCommand(ix.ToolInput)
	if isShellTool(ix.ToolName) && cmd != "" {
		shape, shortShape := normalizeShellCommand(cmd)
		semantic = "tool=" + strings.ToLower(tool) + "|" + shape
		label = "permission " + ix.ToolName + " (" + shortShape + ")"
		sample = clipOneLine(cmd, maxSampleRunes)
		return semantic, label, sample
	}
	actionSig := extractToolActionSignature(ix.ToolInput)
	semantic = "tool=" + strings.ToLower(tool)
	if actionSig != "" {
		semantic += "|" + actionSig
	}
	if to := outwardRecipient(ix); to != "" {
		semantic += "|to=" + to
	}
	if tool == "" {
		tool = "unknown"
	}
	label = "permission " + tool
	if actionSig != "" {
		label += " (" + actionSig + ")"
	}
	sample = clipOneLine(firstNonEmpty(ix.Summary, cmd, ix.ToolName), maxSampleRunes)
	return semantic, label, sample
}

// outwardContentKey reports whether tool-input field k of an outward send carries what is said, not where it goes, or
// is a per-call key. outwardRecipient leaves those out; every other field counts as part of the recipient, so an
// unknown field keeps sends apart rather than coalescing two recipients.
func outwardContentKey(k string) bool {
	switch strings.ToLower(k) {
	case "text", "body", "message", "content", "subject", "title", "html", "markdown", "md", "comment", "note",
		"description", "caption", "attachment", "attachments", "file", "files", "image", "images",
		"idempotency_key", "client_msg_id", "request_id", "dedupe_key", "nonce":
		return true
	}
	return false
}

// outwardRecipient is a short hash of where an outward-send permission card goes, so sends to different chats or
// people never coalesce into one "similar request" (#23404); "" for any other card. The text stays out, so repeated
// sends to one place still coalesce. The manager's own message card names its recipient (channel, chat, sender, reply,
// mentions) in its summary around the editable text; any other card in its tool input's fields but its content.
func outwardRecipient(ix proto.Interaction) string {
	if !ix.OutwardWrite && ix.DecisionClass != proto.DecisionOutward && ownercard.PermissionClass(ix) != proto.DecisionOutward {
		return ""
	}
	where := ix.Summary
	if ix.EditableText != "" {
		if i := strings.LastIndex(where, ix.EditableText); i >= 0 {
			where = where[:i] + where[i+len(ix.EditableText):]
		}
	} else {
		var in map[string]json.RawMessage
		if json.Unmarshal(ix.ToolInput, &in) != nil || len(in) == 0 {
			return ""
		}
		for k := range in {
			if outwardContentKey(k) {
				delete(in, k)
			}
		}
		raw, err := json.Marshal(in) // sorted keys
		if err != nil {
			return ""
		}
		where = string(raw)
	}
	sum := sha256.Sum256([]byte(where))
	return hex.EncodeToString(sum[:8])
}

func isShellTool(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	return n == "bash" || n == "shell" || n == "run_command" || n == "terminal" || strings.HasSuffix(n, "_bash")
}

func extractCommand(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var in struct {
		Command     string `json:"command"`
		CommandLine string `json:"CommandLine"`
		Cmd         string `json:"cmd"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return ""
	}
	return strings.TrimSpace(firstNonEmpty(in.Command, in.CommandLine, in.Cmd))
}

// extractToolActionSignature preserves structural action/method/operation keys from non-shell tool
// inputs so distinct operations on the same MCP or built-in tool never merge into one pattern.
func extractToolActionSignature(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || len(m) == 0 {
		return ""
	}
	keys := []string{"action", "method", "operation", "op", "kind", "type", "subcommand", "mode", "tool"}
	var parts []string
	for _, k := range keys {
		v, ok := m[k]
		if !ok {
			continue
		}
		s, ok := v.(string)
		if !ok {
			continue
		}
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" || len(s) > 48 || looksLikeURL(s) || looksLikePath(s) {
			continue
		}
		parts = append(parts, k+"="+s)
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

func normalizeShellCommand(cmd string) (shape, shortLabel string) {
	segs, ok := shellcmd.Split(cmd)
	if !ok || len(segs) == 0 {
		norm := normalizeFreeText(cmd)
		return "bash-raw:" + norm, clipOneLine(norm, 64)
	}
	parts := make([]string, 0, len(segs))
	for _, seg := range segs {
		parts = append(parts, normalizeShellSegment(seg))
	}
	shape = "bash:" + strings.Join(parts, " ; ")
	shortLabel = clipOneLine(strings.Join(parts, " ; "), 64)
	return shape, shortLabel
}

func normalizeShellSegment(seg shellcmd.Segment) string {
	words := seg.Words
	var out []string
	hasEnv := false
	i := 0
	for i < len(words) && isEnvAssignment(words[i]) {
		hasEnv = true
		i++
	}
	if hasEnv {
		out = append(out, "env")
	}
	if i < len(words) {
		exe := normalizeExecutable(words[i])
		out = append(out, exe)
		i++
		subLimit := subcommandDepth(exe)
		subKept := 0
		for i < len(words) {
			w := words[i]
			if strings.HasPrefix(w, "-") && len(w) > 1 {
				flagTok, takesVal := normalizeFlag(w)
				out = append(out, flagTok)
				if takesVal && i+1 < len(words) {
					i++
					out = append(out, normalizeFlagValue(flagTok, words[i]))
				}
				i++
				continue
			}
			if subKept < subLimit && looksLikeSubcommand(w) {
				out = append(out, strings.ToLower(w))
				subKept++
				i++
				continue
			}
			out = append(out, normalizeArgToken(w))
			i++
		}
	}
	if seg.Redirect != "" {
		out = append(out, normalizeRedirect(seg.Redirect))
	}
	if seg.Subst || seg.ArgSubst {
		out = append(out, "<subst>")
		for _, nested := range seg.Nested {
			nShape, _ := normalizeShellCommand(nested)
			out = append(out, "("+nShape+")")
		}
	}
	return strings.Join(out, " ")
}

func isEnvAssignment(w string) bool {
	eq := strings.IndexByte(w, '=')
	if eq <= 0 {
		return false
	}
	for i, r := range w[:eq] {
		if i == 0 && !unicode.IsLetter(r) && r != '_' {
			return false
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			return false
		}
	}
	return true
}

func normalizeExecutable(w string) string {
	w = strings.TrimSpace(w)
	if w == "" {
		return "<cmd>"
	}
	if strings.Contains(w, "/") {
		base := path.Base(w)
		if base != "" && base != "." && base != "/" {
			return strings.ToLower(base)
		}
	}
	return strings.ToLower(w)
}

// subcommandDepth returns how many leading plain verb tokens define the semantic action of exe.
func subcommandDepth(exe string) int {
	switch exe {
	case "gh", "docker", "kubectl", "helm", "aws", "gcloud", "az", "lark-cli", "personad", "herdr":
		return 2
	case "git", "npm", "pnpm", "yarn", "cargo", "go", "pip", "pip3", "uv", "brew", "apt", "apt-get",
		"systemctl", "launchctl", "tailscale", "terraform", "make":
		return 1
	default:
		return 0
	}
}

func looksLikeSubcommand(w string) bool {
	if w == "" || len(w) > 32 || looksLikeURL(w) || looksLikePath(w) || looksLikeNumericOrID(w) {
		return false
	}
	for i, r := range w {
		if i == 0 && !unicode.IsLetter(r) {
			return false
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' && r != ':' {
			return false
		}
	}
	return true
}

func normalizeFlag(w string) (flag string, consumesNext bool) {
	if name, val, hasEq := strings.Cut(w, "="); hasEq {
		lname := strings.ToLower(name)
		if isMethodFlag(lname) {
			return lname + "=" + strings.ToUpper(strings.TrimSpace(val)), false
		}
		if isInlineCodeFlag(lname) {
			return lname + "=" + normalizeFreeText(val), false
		}
		return lname + "=" + normalizeArgToken(val), false
	}
	// Preserve case-sensitive single-letter flags that carry distinct meanings (e.g. -f vs -F, -X, -H, -C).
	switch w {
	case "-X", "-F", "-H", "-C":
		return w, true
	case "-f":
		return "-f", false
	}
	switch strings.ToLower(w) {
	case "--request", "-m", "--method", "-c", "-e", "--eval",
		"-o", "--output", "-d", "--data", "--data-raw", "--data-binary", "--data-urlencode",
		"--file", "--form", "--header", "--url":
		return strings.ToLower(w), true
	}
	// Preserve exact flag token (e.g., -rf, --force, --delete, --hard) so destructive flags stay distinct.
	return w, false
}

func isMethodFlag(flag string) bool {
	return flag == "-x" || flag == "--request" || flag == "--method"
}

func isInlineCodeFlag(flag string) bool {
	return flag == "-c" || flag == "-e" || flag == "--eval"
}

func normalizeFlagValue(flag, val string) string {
	lf := strings.ToLower(flag)
	if isMethodFlag(lf) {
		return strings.ToUpper(strings.TrimSpace(val))
	}
	if isInlineCodeFlag(lf) {
		return normalizeFreeText(val)
	}
	return normalizeArgToken(val)
}

func normalizeRedirect(redir string) string {
	hasAppend := strings.Contains(redir, ">>")
	hasOut := strings.Contains(redir, ">")
	hasIn := strings.Contains(redir, "<")
	switch {
	case hasAppend:
		return "redir:>>"
	case hasOut:
		return "redir:>"
	case hasIn:
		return "redir:<"
	default:
		return "redir"
	}
}

func normalizeArgToken(w string) string {
	w = strings.TrimSpace(w)
	if w == "" {
		return "<val>"
	}
	if looksLikeURL(w) {
		return "<url>"
	}
	if looksLikePath(w) {
		return "<path>"
	}
	if looksLikeNumericOrID(w) {
		return "<val>"
	}
	return "<arg>"
}

func looksLikeURL(w string) bool {
	lw := strings.ToLower(w)
	return strings.HasPrefix(lw, "http://") || strings.HasPrefix(lw, "https://") ||
		strings.HasPrefix(lw, "ftp://") || strings.HasPrefix(lw, "s3://") ||
		strings.HasPrefix(lw, "ssh://") || strings.HasPrefix(lw, "ws://") || strings.HasPrefix(lw, "wss://")
}

func looksLikePath(w string) bool {
	if strings.HasPrefix(w, "/") || strings.HasPrefix(w, "./") || strings.HasPrefix(w, "../") || strings.HasPrefix(w, "~/") {
		return true
	}
	if strings.Contains(w, "/") || strings.Contains(w, `\`) {
		return true
	}
	if dot := strings.LastIndexByte(w, '.'); dot > 0 && dot < len(w)-1 {
		ext := w[dot+1:]
		if len(ext) >= 1 && len(ext) <= 6 && isASCIIAlphaNum(ext) {
			return true
		}
	}
	return false
}

func looksLikeNumericOrID(w string) bool {
	digits := 0
	hexes := 0
	for _, r := range w {
		if r >= '0' && r <= '9' {
			digits++
			hexes++
		} else if (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') || r == '-' || r == '_' {
			hexes++
		}
	}
	if digits == len(w) && digits > 0 {
		return true
	}
	// UUIDs, long hex hashes, or identifiers with digits (e.g. item_123, req-42).
	return digits > 0 && (len(w) >= 8 && hexes == len(w) || digits*2 >= len(w))
}

func isASCIIAlphaNum(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func normalizeFreeText(s string) string {
	fields := strings.Fields(strings.ToLower(s))
	if len(fields) == 0 {
		return ""
	}
	out := make([]string, 0, min(len(fields), 24))
	for _, f := range fields {
		if len(out) >= 24 {
			break
		}
		trimmed := strings.Trim(f, `"'(),;[]{}`)
		switch {
		case trimmed == "":
			continue
		case looksLikeURL(trimmed):
			out = append(out, "<url>")
		case looksLikePath(trimmed):
			out = append(out, "<path>")
		case looksLikeNumericOrID(trimmed):
			out = append(out, "<val>")
		default:
			out = append(out, replaceDigits(trimmed))
		}
	}
	return strings.Join(out, " ")
}

func replaceDigits(s string) string {
	var b strings.Builder
	inDigit := false
	for _, r := range s {
		if unicode.IsDigit(r) {
			if !inDigit {
				b.WriteString("<n>")
				inDigit = true
			}
			continue
		}
		inDigit = false
		b.WriteRune(r)
	}
	return b.String()
}

func questionPattern(ix proto.Interaction) (semantic, label, sample string) {
	tool := strings.ToLower(strings.TrimSpace(ix.ToolName))
	var stems []string
	var firstQ string
	for _, q := range ix.Questions {
		if firstQ == "" {
			firstQ = strings.TrimSpace(firstNonEmpty(q.Question, q.Header))
		}
		stem := normalizeFreeText(firstNonEmpty(q.Question, q.Header))
		if stem != "" {
			stems = append(stems, stem)
		}
	}
	if len(stems) == 0 && ix.Summary != "" {
		stems = append(stems, normalizeFreeText(ix.Summary))
		firstQ = ix.Summary
	}
	semantic = "qtool=" + tool + "|q=" + strings.Join(stems, " || ")
	label = "question"
	if ix.ToolName != "" {
		label += " " + ix.ToolName
	}
	if firstQ != "" {
		label += " (" + clipOneLine(firstQ, 48) + ")"
	}
	sample = clipOneLine(firstNonEmpty(firstQ, ix.Summary), maxSampleRunes)
	return semantic, label, sample
}

func planPattern(ix proto.Interaction) (semantic, label, sample string) {
	firstLine := ""
	for _, line := range strings.Split(ix.Plan, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			firstLine = line
			break
		}
	}
	semantic = "plan=" + strings.ToLower(strings.TrimSpace(ix.PlanThen)) + "|" + normalizeFreeText(firstLine)
	label = "plan"
	if firstLine != "" {
		label += " (" + clipOneLine(firstLine, 48) + ")"
	}
	sample = clipOneLine(firstNonEmpty(firstLine, ix.Summary), maxSampleRunes)
	return semantic, label, sample
}

func screenPattern(ix proto.Interaction) (semantic, label, sample string) {
	if d := ix.Dialog; d != nil {
		qNorm := normalizeFreeText(d.Question)
		cmdShape := ""
		if strings.TrimSpace(d.Command) != "" {
			cmdShape, _ = normalizeShellCommand(d.Command)
		}
		var optLabels []string
		for _, o := range d.Options {
			if o.Kind == "" && strings.TrimSpace(o.Label) != "" {
				optLabels = append(optLabels, normalizeFreeText(o.Label))
			}
		}
		semantic = "screen:dialog|risk=" + string(d.Risk) + "|q=" + qNorm + "|cmd=" + cmdShape + "|opts=" + strings.Join(optLabels, "/")
		label = "screen dialog (" + clipOneLine(firstNonEmpty(d.Command, d.Question), 48) + ")"
		sample = clipOneLine(firstNonEmpty(d.Command, d.Question), maxSampleRunes)
		return semantic, label, sample
	}
	norm := normalizeFreeText(ix.Screen)
	semantic = "screen:raw|" + norm
	label = "screen prompt"
	sample = clipOneLine(ix.Screen, maxSampleRunes)
	return semantic, label, sample
}

func elicitationPattern(ix proto.Interaction) (semantic, label, sample string) {
	msg := ""
	mode := ""
	if ix.Elicitation != nil {
		msg = ix.Elicitation.Message
		mode = ix.Elicitation.Mode
	}
	semantic = "elicit=" + strings.ToLower(strings.TrimSpace(ix.MCPServerName)) + "|" + strings.ToLower(strings.TrimSpace(mode)) + "|" + normalizeFreeText(msg)
	label = "elicitation"
	if ix.MCPServerName != "" {
		label += " " + ix.MCPServerName
	}
	sample = clipOneLine(firstNonEmpty(msg, ix.Summary), maxSampleRunes)
	return semantic, label, sample
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func clipOneLine(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return string(r[:maxRunes-1]) + "…"
}

// EscalatedFingerprint computes a content fingerprint for recreated terminal dialogs and question cards
// so already-escalated asks are not re-locked under a supervisor after restart or dialog recreation.
func EscalatedFingerprint(machine string, ix proto.Interaction) string {
	if ix.Kind != proto.IxScreen && ix.Kind != proto.IxQuestion {
		return ""
	}
	h := sha256.New()
	switch ix.Kind {
	case proto.IxScreen:
		if ix.Dialog == nil {
			return ""
		}
		h.Write([]byte(strings.TrimSpace(ix.Dialog.Question)))
		h.Write([]byte{'\n'})
		h.Write([]byte(strings.TrimSpace(ix.Dialog.Command)))
		for _, o := range ix.Dialog.Options {
			h.Write([]byte{'\n'})
			h.Write([]byte(strings.TrimSpace(o.Label)))
		}
	case proto.IxQuestion:
		if len(ix.Questions) == 0 {
			return ""
		}
		for _, q := range ix.Questions {
			h.Write([]byte(strings.TrimSpace(q.Question)))
			h.Write([]byte{'\n'})
			for _, o := range q.Options {
				h.Write([]byte(strings.TrimSpace(o.Label)))
				h.Write([]byte{'\n'})
			}
		}
	}
	return machine + "|" + ix.SessionID + "|" + ix.Kind + "|" + hex.EncodeToString(h.Sum(nil)[:8])
}

// questionTexts extracts the lower-cased question wordings on ix for telling two cards of one ask apart.
func questionTexts(ix proto.Interaction) []string {
	var out []string
	seen := map[string]bool{}
	add := func(t string) {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" || seen[t] {
			return
		}
		seen[t] = true
		out = append(out, t)
	}
	for _, q := range ix.Questions {
		add(q.Question)
		add(q.Header)
	}
	if ix.Dialog != nil {
		add(ix.Dialog.Question)
	}
	return out
}

// questionTextsOverlap reports whether two cards ask the same thing. A short fragment does not count:
// a header of a few letters would match an unrelated question.
func questionTextsOverlap(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
			short, long := x, y
			if len(long) < len(short) {
				short, long = long, short
			}
			if utf8.RuneCountInString(short) >= 8 && strings.Contains(long, short) {
				return true
			}
		}
	}
	return false
}

// PositiveResolution reports whether r represents an explicit approval or answer that resolves the
// underlying pattern and should reset burst/breaker state. Denials, dismissals, cancellations, and
// expirations return false so repeated retries of denied or timed-out requests still coalesce and trip.
func PositiveResolution(ix proto.Interaction, r proto.Resolution, status string) bool {
	if status != "resolved" || r.Dismiss || r.Cancel {
		return false
	}
	switch ix.Kind {
	case proto.IxPermission:
		return r.Allow != nil && *r.Allow
	case proto.IxPlan:
		return r.Approve != nil && *r.Approve
	case proto.IxQuestion:
		return len(r.Answers) > 0
	case proto.IxScreen:
		return strings.TrimSpace(r.Option) != "" || strings.TrimSpace(r.Text) != "" || len(r.Keys) > 0
	case proto.IxElicitation:
		return r.Action == "accept"
	default:
		return false
	}
}
