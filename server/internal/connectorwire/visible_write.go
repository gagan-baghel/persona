package connectorwire

import (
	"fmt"
	"slices"
	"strings"
)

// Visible-write audience wire values (schema/extension/manifest.schema.json VisibleWriteAudience).
const (
	VisibleWriteAudienceReadOnly       = "read_only"
	VisibleWriteAudienceMachineOrAdmin = "machine_or_admin"
	VisibleWriteAudienceOwnerInternal  = "owner_internal"
	VisibleWriteAudienceHumanExternal  = "human_external"
)

// Visible-write content format wire values (schema/extension/manifest.schema.json VisibleWriteFormat).
const (
	VisibleWriteFormatPlain       = "plain"
	VisibleWriteFormatMarkdown    = "markdown"
	VisibleWriteFormatHTML        = "html"
	VisibleWriteFormatXMLFragment = "xml_fragment"
)

// Bounds matching schema/extension/manifest.schema.json for visible-write metadata.
const (
	VisibleWritesMost        = 64
	VisibleTextFieldsMost    = 32
	VisibleFieldPathMaxLen   = 128
	VisibleFieldPathMaxDepth = 16
	HandlePrefixesMost       = 32
	HandlePrefixMinLen       = 2
	HandlePrefixMaxLen       = 24
	AutolinksMost            = 16
	AutolinkMaxLen           = 16
)

// VisibleWritePolicy declares the audience, content format, and human-visible argument field paths
// for one exact write action of a connector (Manifest.VisibleWrites).
type VisibleWritePolicy struct {
	// Action is the exact action name (no pattern), starting with <connector id>_.
	Action string `json:"action"`
	// Audience declares who reads the write's output: read_only, machine_or_admin, owner_internal, or human_external.
	Audience string `json:"audience"`
	// Format declares the content syntax in VisibleTextFields: plain (default), markdown, html, or xml_fragment.
	Format string `json:"format,omitempty"`
	// VisibleTextFields lists argument JSON field paths carrying human-visible prose
	// (supports top-level, dot-nested, and array-wildcard paths such as "operations[].text").
	VisibleTextFields []string `json:"visible_text_fields,omitempty"`
}

// Equal reports whether p and other carry the exact same visible-write declaration.
func (p VisibleWritePolicy) Equal(other VisibleWritePolicy) bool {
	return p.Action == other.Action &&
		p.Audience == other.Audience &&
		p.Format == other.Format &&
		slices.Equal(p.VisibleTextFields, other.VisibleTextFields)
}

// ValidVisibleWriteAudience reports whether s is one of the closed VisibleWriteAudience values.
func ValidVisibleWriteAudience(s string) bool {
	switch s {
	case VisibleWriteAudienceReadOnly,
		VisibleWriteAudienceMachineOrAdmin,
		VisibleWriteAudienceOwnerInternal,
		VisibleWriteAudienceHumanExternal:
		return true
	default:
		return false
	}
}

// ValidVisibleWriteFormat reports whether s is one of the closed VisibleWriteFormat values.
func ValidVisibleWriteFormat(s string) bool {
	switch s {
	case VisibleWriteFormatPlain,
		VisibleWriteFormatMarkdown,
		VisibleWriteFormatHTML,
		VisibleWriteFormatXMLFragment:
		return true
	default:
		return false
	}
}

// ValidVisibleFieldPath reports whether s is a valid visible_text_fields path:
// 1..128 ASCII bytes, at most 16 dot-separated segments, matching
// ^[A-Za-z_][A-Za-z0-9_]*(\[\])?(\.[A-Za-z_][A-Za-z0-9_]*(\[\])?)*$.
func ValidVisibleFieldPath(s string) bool {
	if s == "" || len(s) > VisibleFieldPathMaxLen {
		return false
	}
	segments := 0
	for start := 0; start < len(s); {
		segments++
		if segments > VisibleFieldPathMaxDepth {
			return false
		}
		end := strings.IndexByte(s[start:], '.')
		var seg string
		if end < 0 {
			seg = s[start:]
			start = len(s)
		} else {
			seg = s[start : start+end]
			start += end + 1
			if start == len(s) {
				return false // trailing dot
			}
		}
		seg = strings.TrimSuffix(seg, "[]")
		if seg == "" {
			return false
		}
		if !isFieldIdentStart(seg[0]) {
			return false
		}
		for i := 1; i < len(seg); i++ {
			if !isFieldIdentPart(seg[i]) {
				return false
			}
		}
	}
	return true
}

// VisibleFieldRoot returns the top-level JSON object property name referenced by a valid field path
// (for example "operations[].text" -> "operations", "payload.body" -> "payload", "text" -> "text").
func VisibleFieldRoot(fieldPath string) string {
	seg := fieldPath
	if before, _, ok := strings.Cut(seg, "."); ok {
		seg = before
	}
	return strings.TrimSuffix(seg, "[]")
}

// CheckVisibleTextFields validates a visible_text_fields slice for bounds, syntax, and uniqueness.
func CheckVisibleTextFields(where string, fields []string) error {
	if len(fields) > VisibleTextFieldsMost {
		return fmt.Errorf("%s: at most %d visible_text_fields", where, VisibleTextFieldsMost)
	}
	seen := make(map[string]bool, len(fields))
	for i, f := range fields {
		if !ValidVisibleFieldPath(f) {
			return fmt.Errorf("%s.visible_text_fields[%d]: invalid field path %q", where, i, f)
		}
		if seen[f] {
			return fmt.Errorf("%s.visible_text_fields[%d]: duplicate field path %q", where, i, f)
		}
		seen[f] = true
	}
	return nil
}

// CheckVisibleWritePolicies validates a connector's visible_writes declarations: bounded count,
// exact action names starting with <id>_ without control/pattern bytes, unique actions, valid
// non-read_only closed audience, valid optional format, and valid unique field paths.
func CheckVisibleWritePolicies(id string, policies []VisibleWritePolicy) error {
	if len(policies) > VisibleWritesMost {
		return fmt.Errorf("visible_writes: at most %d entries", VisibleWritesMost)
	}
	seen := make(map[string]bool, len(policies))
	for i, p := range policies {
		where := fmt.Sprintf("visible_writes[%d]", i)
		if !validVisibleWriteActionName(id, p.Action) {
			return fmt.Errorf("%s: action %q must be one exact action of connector %s (%s_…)", where, p.Action, id, id)
		}
		if seen[p.Action] {
			return fmt.Errorf("%s: action %q is listed more than once", where, p.Action)
		}
		seen[p.Action] = true
		if !ValidVisibleWriteAudience(p.Audience) {
			return fmt.Errorf("%s: audience %q must be machine_or_admin, owner_internal or human_external", where, p.Audience)
		}
		if p.Audience == VisibleWriteAudienceReadOnly {
			return fmt.Errorf("%s: write action %q cannot declare audience read_only", where, p.Action)
		}
		if p.Format != "" && !ValidVisibleWriteFormat(p.Format) {
			return fmt.Errorf("%s: format %q must be plain, markdown, html or xml_fragment", where, p.Format)
		}
		if err := CheckVisibleTextFields(where, p.VisibleTextFields); err != nil {
			return err
		}
	}
	return nil
}

func validVisibleWriteActionName(id, action string) bool {
	if action == "" || !strings.HasPrefix(action, id+"_") || len(action) == len(id)+1 {
		return false
	}
	for i := 0; i < len(action); i++ {
		b := action[i]
		if b <= 0x20 || b == 0x7f || b == '*' || b == '?' || b == '[' || b == ']' || b == '\\' {
			return false
		}
	}
	return true
}

// CheckHandlePrefixes validates connector-declared opaque handle prefixes (2..24 ASCII bytes,
// leading letter then [A-Za-z0-9_:-], containing at least one delimiter '_', '-', or ':',
// unique, at most 32). Requiring a delimiter prevents short English word prefixes like "in" or "re"
// from false-flagging ordinary words as handles.
func CheckHandlePrefixes(prefixes []string) error {
	if len(prefixes) > HandlePrefixesMost {
		return fmt.Errorf("handle_prefixes: at most %d entries", HandlePrefixesMost)
	}
	seen := make(map[string]bool, len(prefixes))
	for i, p := range prefixes {
		if len(p) < HandlePrefixMinLen || len(p) > HandlePrefixMaxLen || !isASCIILetterByte(p[0]) {
			return fmt.Errorf("handle_prefixes[%d]: invalid prefix %q", i, p)
		}
		hasDelimiter := false
		for j := 1; j < len(p); j++ {
			b := p[j]
			if b == '_' || b == ':' || b == '-' {
				hasDelimiter = true
				continue
			}
			if !(isASCIILetterByte(b) || (b >= '0' && b <= '9')) {
				return fmt.Errorf("handle_prefixes[%d]: invalid prefix %q", i, p)
			}
		}
		if !hasDelimiter {
			return fmt.Errorf("handle_prefixes[%d]: prefix %q must include a delimiter ('_', '-', or ':')", i, p)
		}
		if seen[p] {
			return fmt.Errorf("handle_prefixes[%d]: duplicate prefix %q", i, p)
		}
		seen[p] = true
	}
	return nil
}

// CheckAutolinks validates connector-declared autolink prefixes (1..16 printable non-space ASCII bytes,
// unique, at most 16).
func CheckAutolinks(autolinks []string) error {
	if len(autolinks) > AutolinksMost {
		return fmt.Errorf("autolinks: at most %d entries", AutolinksMost)
	}
	seen := make(map[string]bool, len(autolinks))
	for i, a := range autolinks {
		if len(a) == 0 || len(a) > AutolinkMaxLen {
			return fmt.Errorf("autolinks[%d]: invalid autolink %q", i, a)
		}
		for j := 0; j < len(a); j++ {
			if a[j] < 0x21 || a[j] > 0x7e {
				return fmt.Errorf("autolinks[%d]: invalid autolink %q", i, a)
			}
		}
		if seen[a] {
			return fmt.Errorf("autolinks[%d]: duplicate autolink %q", i, a)
		}
		seen[a] = true
	}
	return nil
}

func isASCIILetterByte(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func isFieldIdentStart(b byte) bool {
	return isASCIILetterByte(b) || b == '_'
}

func isFieldIdentPart(b byte) bool {
	return isFieldIdentStart(b) || (b >= '0' && b <= '9')
}
