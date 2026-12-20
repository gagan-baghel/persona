package extmgr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

// observeConnectorSent runs Persona's strictly Layer 1, observation-only visible-write boundary
// against a completed connector write. It never mutates payloads, never blocks, and never logs raw text.
// When fallbackText is empty and visible fields are extracted from args (for example HTML-only mail_send
// or workspace propose_update operations), it also returns a plain visible text sample for language detection.
func observeConnectorSent(c connector.Connector, action string, args json.RawMessage, fallbackText string) (visiblewrite.Result, string) {
	var manifest connector.Manifest
	if c != nil {
		manifest = c.Manifest()
	}
	var mp *connectorwire.VisibleWritePolicy
	if pol, ok := manifest.VisibleWritePolicyFor(action); ok {
		mp = &pol
	} else if connector.WorkspaceOperation(action) == wire.WorkspaceOperationProposeUpdate {
		wsPol := connectorwire.VisibleWritePolicy{
			Action:            action,
			Audience:          connectorwire.VisibleWriteAudienceHumanExternal,
			Format:            connectorwire.VisibleWriteFormatPlain,
			VisibleTextFields: []string{"operations[].text"},
		}
		mp = &wsPol
	}
	policy := visiblewrite.ResolvePolicy(action, mp, true)
	if !policy.Audience().IsHumanExternal() {
		return visiblewrite.PrepareVisibleWrite(policy), ""
	}

	opts := make([]visiblewrite.PrepareOption, 0, 4)
	var sample string
	trimmedArgs := bytes.TrimSpace(args)
	useArgs := len(trimmedArgs) > 0 && string(trimmedArgs) != "null" && string(trimmedArgs) != "{}"
	if useArgs {
		fields := policy.VisibleTextFields()
		if len(fields) == 0 {
			fields = visiblewrite.FallbackVisibleTextFields()
		}
		if vals := visiblewrite.ExtractFieldValues(trimmedArgs, fields); len(vals) > 0 {
			opts = append(opts, visiblewrite.WithArgsJSON(trimmedArgs))
			if strings.TrimSpace(fallbackText) == "" {
				sample = visibleSampleForLang(vals, policy.Format())
			}
		} else if strings.TrimSpace(fallbackText) != "" {
			opts = append(opts, visiblewrite.WithDeltaText(fallbackText))
		}
	} else if strings.TrimSpace(fallbackText) != "" {
		opts = append(opts, visiblewrite.WithDeltaText(fallbackText))
	}
	if len(manifest.HandlePrefixes) > 0 {
		opts = append(opts, visiblewrite.WithHandlePrefixes(manifest.HandlePrefixes))
	}
	if len(manifest.Autolinks) > 0 {
		opts = append(opts, visiblewrite.WithAutolinks(manifest.Autolinks))
	}
	return visiblewrite.PrepareVisibleWrite(policy, opts...), sample
}

func visibleSampleForLang(vals []string, policyFmt visiblewrite.ContentFormat) string {
	parts := make([]string, 0, len(vals))
	for _, v := range vals {
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			continue
		}
		var cleaned string
		switch {
		case policyFmt == visiblewrite.FormatHTML || policyFmt == visiblewrite.FormatXMLFragment:
			cleaned = visiblewrite.ExtractVisibleText(trimmed, policyFmt)
		case strings.Contains(trimmed, "<") && strings.Contains(trimmed, ">"):
			cleaned = visiblewrite.ExtractVisibleText(trimmed, visiblewrite.FormatHTML)
		default:
			cleaned = trimmed
		}
		if cleaned != "" {
			parts = append(parts, cleaned)
		}
	}
	return strings.Join(parts, "\n")
}

// observeMCPToolWrite evaluates a succeeded extension mcp_tools call or write against the unified
// Layer 1 visible-write boundary. Write tools fail closed to AudienceHumanExternal unless explicitly
// declared owner_internal/machine_or_admin; read tools are skipped unless they explicitly declare
// AudienceHumanExternal (such as webpublishing_publish).
func observeMCPToolWrite(extID, name string, item extension.MCPToolItem, isWrite bool, args json.RawMessage, logf func(string, ...any)) visiblewrite.Result {
	if strings.TrimSpace(name) == "webpublishing_publish" && !isWebPublishingPublishAction(args) {
		return visiblewrite.Result{}
	}
	var mp *connectorwire.VisibleWritePolicy
	aud := strings.TrimSpace(item.Audience)
	if aud != "" || len(item.VisibleTextFields) > 0 {
		if aud == "" && isWrite {
			aud = connectorwire.VisibleWriteAudienceHumanExternal
		}
		if aud != "" {
			pol := connectorwire.VisibleWritePolicy{
				Action:            name,
				Audience:          aud,
				Format:            connectorwire.VisibleWriteFormatPlain,
				VisibleTextFields: item.VisibleTextFields,
			}
			mp = &pol
		}
	}
	policy := visiblewrite.ResolvePolicy(name, mp, isWrite)
	res := visiblewrite.PrepareVisibleWrite(policy, visiblewrite.WithArgsJSON(args))
	if res.HasFindings() && logf != nil {
		draftHash := visiblewrite.CanonicalToolRawJSONPayloadHash(name, args, visiblewrite.NewPayloadTarget(visiblewrite.ChannelGeneric, extID))
		logf("visiblewrite: %s", formatVisibleWriteTelemetryLog("mcp_tool", "", name, res, draftHash, 0))
	}
	return res
}

// isWebPublishingPublishAction reports whether raw args for webpublishing_publish invoke the
// publish sub-action (explicit "publish" or omitted default); all other sub-actions (list, withdraw,
// unpublish, state_*, guest_append) and unknown actions are skipped.
func isWebPublishingPublishAction(args json.RawMessage) bool {
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) == 0 || string(trimmed) == "null" || string(trimmed) == "{}" {
		return true
	}
	var req struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal(trimmed, &req); err != nil {
		return false
	}
	act := strings.ToLower(strings.TrimSpace(req.Action))
	return act == "" || act == "publish"
}

// observeExtensionSentText runs Layer 1 observation on text reported via sent.record using
// connector-manifest opaque handle prefixes and platform autolinks when declared.
func observeExtensionSentText(connectorID, text string, handlePrefixes, autolinks []string) visiblewrite.Result {
	policy := visiblewrite.NewToolPolicy(
		sentRecordAction,
		visiblewrite.AudienceHumanExternal,
		visiblewrite.WithFormat(visiblewrite.FormatPlain),
	)
	opts := []visiblewrite.PrepareOption{visiblewrite.WithDeltaText(text)}
	if len(handlePrefixes) > 0 {
		opts = append(opts, visiblewrite.WithHandlePrefixes(handlePrefixes))
	}
	if strings.EqualFold(strings.TrimSpace(connectorID), "github") {
		opts = append(opts, visiblewrite.WithAutolinks([]string{"#"}))
	}
	if len(autolinks) > 0 {
		opts = append(opts, visiblewrite.WithAutolinks(autolinks))
	}
	return visiblewrite.PrepareVisibleWrite(policy, opts...)
}

// ConnectorVisibleMeta returns cloned copies of connector-declared HandlePrefixes and Autolinks
// from the live connector registry, falling back to the extension manifest registry when available.
func (h *Manager) ConnectorVisibleMeta(connectorID string) (handlePrefixes, autolinks []string) {
	prefixes, links := connectorVisibleMeta(h, nil, "", connectorID)
	return slices.Clone(prefixes), slices.Clone(links)
}

// connectorVisibleMeta returns connector-declared HandlePrefixes and Autolinks from the live
// connector registry when registered, falling back to the extension manifest registry when available.
func connectorVisibleMeta(h *Manager, extReg *extension.Registry, extID, connectorID string) (handlePrefixes, autolinks []string) {
	connID := strings.TrimSpace(connectorID)
	if connID == "" {
		return nil, nil
	}
	if h != nil && h.connectors != nil {
		if c := h.connectors.Get(connID); c != nil {
			m := c.Manifest()
			if len(m.HandlePrefixes) > 0 || len(m.Autolinks) > 0 {
				return m.HandlePrefixes, m.Autolinks
			}
		}
	}
	if extReg == nil && h != nil && h.extensions != nil {
		extReg = h.extensions.reg
	}
	if extReg == nil {
		return nil, nil
	}
	if extID != "" {
		if p := extReg.Get(extID); p != nil && p.Manifest != nil {
			for _, c := range p.Manifest.Connectors() {
				if c.ID == connID {
					return c.HandlePrefixes, c.Autolinks
				}
			}
		}
		return nil, nil
	}
	for _, p := range extReg.Snapshots() {
		if p == nil || p.Manifest == nil {
			continue
		}
		for _, c := range p.Manifest.Connectors() {
			if c.ID == connID {
				return c.HandlePrefixes, c.Autolinks
			}
		}
	}
	return nil, nil
}

// nodeSentVisiblePolicy maps a proxied node write route (RecordNodeSent) to the matching built-in
// larkcli visible-write policy covering IM, docx/docs, sheets, and bitable/base writes.
func nodeSentVisiblePolicy(method, path string) (visiblewrite.ToolPolicy, bool) {
	if isNodeMessageTextRoute(method, path) {
		if strings.HasSuffix(strings.TrimRight(path, "/"), "/replies") {
			return visiblewrite.LookupBuiltin("larkcli:im.reply")
		}
		return visiblewrite.LookupBuiltin("larkcli:im.send")
	}
	if method == http.MethodDelete || !nodeSentWrite(method, path) {
		return visiblewrite.ToolPolicy{}, false
	}
	cleanPath, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(path)), "?")
	trimmed := strings.Trim(cleanPath, "/")
	if trimmed == "" {
		return visiblewrite.ToolPolicy{}, false
	}
	switch {
	case trimmed == "documents/edit" || strings.HasPrefix(trimmed, "documents/edit/"):
		return visiblewrite.LookupBuiltin("larkcli:docs.update")
	case trimmed == "documents/comments" || strings.HasPrefix(trimmed, "documents/comments/"):
		return visiblewrite.NewToolPolicy("larkcli:docs.comment", visiblewrite.AudienceHumanExternal, visiblewrite.WithFormat(visiblewrite.FormatPlain)), true
	case strings.HasPrefix(trimmed, "open-apis/docx/") || strings.HasPrefix(trimmed, "open-apis/doc/") ||
		trimmed == "docs" || strings.HasPrefix(trimmed, "docs/"):
		if hasLowerPathSegment(trimmed, "comments") {
			return visiblewrite.NewToolPolicy("larkcli:docs.comment", visiblewrite.AudienceHumanExternal, visiblewrite.WithFormat(visiblewrite.FormatPlain)), true
		}
		if strings.Contains(trimmed, "/blocks") || strings.Contains(trimmed, "+block-replace") || strings.Contains(trimmed, "block_replace") {
			return visiblewrite.LookupBuiltin("larkcli:docs.block_replace")
		}
		if method == http.MethodPost && (strings.HasSuffix(trimmed, "/documents") || trimmed == "docs" ||
			strings.Contains(trimmed, "+create") || strings.HasSuffix(trimmed, "/create")) {
			return visiblewrite.LookupBuiltin("larkcli:docs.create")
		}
		return visiblewrite.LookupBuiltin("larkcli:docs.update")
	case strings.HasPrefix(trimmed, "open-apis/sheets/") || trimmed == "sheets" || strings.HasPrefix(trimmed, "sheets/"):
		return visiblewrite.LookupBuiltin("larkcli:sheets.write")
	case strings.HasPrefix(trimmed, "open-apis/bitable/") || trimmed == "bitable" || strings.HasPrefix(trimmed, "bitable/") ||
		trimmed == "base" || strings.HasPrefix(trimmed, "base/"):
		return visiblewrite.LookupBuiltin("larkcli:bitable.write")
	case strings.HasPrefix(trimmed, "open-apis/im/"):
		if strings.Contains(trimmed, "/reactions") || strings.Contains(trimmed, "/read_users") {
			return visiblewrite.ToolPolicy{}, false
		}
		if strings.Contains(trimmed, "/reply") || strings.Contains(trimmed, "/replies") {
			return visiblewrite.LookupBuiltin("larkcli:im.reply")
		}
		if strings.Contains(trimmed, "/messages") {
			return visiblewrite.LookupBuiltin("larkcli:im.send")
		}
	}
	return visiblewrite.ToolPolicy{}, false
}

func hasLowerPathSegment(trimmed, want string) bool {
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == want {
			return true
		}
	}
	return false
}

const maxNodeDocObservePathBytes = 512

func parseSafeObservePathSegments(rawPath string) ([]string, bool) {
	if rawPath == "" || !utf8.ValidString(rawPath) || strings.ContainsAny(rawPath, "#\\") {
		return nil, false
	}
	for _, r := range rawPath {
		if unicode.IsControl(r) {
			return nil, false
		}
	}
	beforeQuery, _, _ := strings.Cut(rawPath, "?")
	if !strings.HasPrefix(beforeQuery, "/") {
		return nil, false
	}
	trimmed := strings.TrimSuffix(strings.TrimPrefix(beforeQuery, "/"), "/")
	if trimmed == "" {
		return nil, false
	}
	rawSegs := strings.Split(trimmed, "/")
	segs := make([]string, 0, len(rawSegs))
	for _, rawSeg := range rawSegs {
		if rawSeg == "" || rawSeg == "." || rawSeg == ".." {
			return nil, false
		}
		unesc, err := url.PathUnescape(rawSeg)
		if err != nil || unesc == "" || unesc == "." || unesc == ".." || strings.ContainsAny(unesc, "/\\") {
			return nil, false
		}
		for _, r := range unesc {
			if unicode.IsControl(r) {
				return nil, false
			}
		}
		segs = append(segs, unesc)
	}
	return segs, true
}

func isNodeDocObservePath(rawPath string) bool {
	segs, ok := parseSafeObservePathSegments(rawPath)
	if !ok {
		return false
	}
	first := strings.ToLower(segs[0])
	switch first {
	case "open-apis":
		if len(segs) < 2 {
			return false
		}
		second := strings.ToLower(segs[1])
		if second != "docx" && second != "doc" {
			return false
		}
		if len(segs) >= 6 && strings.EqualFold(segs[3], "documents") &&
			strings.EqualFold(segs[4], "blocks") && strings.EqualFold(segs[5], "convert") {
			return false
		}
		if len(segs) >= 4 && strings.EqualFold(segs[3], "convert") {
			return false
		}
		return true
	case "docx", "docs", "documents":
		return true
	}
	return false
}

// formatVisibleWriteLog formats strictly anonymous observation counters (never raw prose or raw IDs).
func formatVisibleWriteLog(surface, connectorID, tool string, res visiblewrite.Result) string {
	return formatObservationsWithLeaksLog(surface, connectorID, tool, res.Observations(), res.InternalKeyLeakCount())
}

func formatVisibleWriteTelemetryLog(surface, connectorID, tool string, res visiblewrite.Result, draftHash string, unresolvedEntities int) string {
	base := formatVisibleWriteLog(surface, connectorID, tool, res)
	var extra []string
	if trimmed := strings.ToLower(strings.TrimSpace(draftHash)); isValidHexSHA256(trimmed) {
		extra = append(extra, "draft_hash="+trimmed[:12])
	}
	if unresolvedEntities > 0 {
		extra = append(extra, fmt.Sprintf("unresolved_entities=%d", unresolvedEntities))
	}
	if len(extra) == 0 {
		return base
	}
	if base == "" {
		return strings.Join(extra, " ")
	}
	return base + " " + strings.Join(extra, " ")
}

func isValidHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func formatObservationsLog(surface, connectorID, tool string, obs []proto.VoiceLintObservation) string {
	return formatObservationsWithLeaksLog(surface, connectorID, tool, obs, 0)
}

func formatObservationsWithLeaksLog(surface, connectorID, tool string, obs []proto.VoiceLintObservation, leakCount int) string {
	var parts []string
	if surface != "" {
		parts = append(parts, "surface="+surface)
	}
	if connectorID != "" {
		parts = append(parts, "connector="+connectorID)
	}
	if tool != "" {
		parts = append(parts, "tool="+tool)
	}
	if len(obs) > 0 {
		codes := make([]string, 0, len(obs))
		for _, o := range obs {
			codes = append(codes, fmt.Sprintf("%s:%d", o.Code, o.Count))
		}
		parts = append(parts, "observations="+strings.Join(codes, ","))
	}
	if leakCount > 0 {
		parts = append(parts, fmt.Sprintf("internal_key_leaks=%d", leakCount))
	}
	return strings.Join(parts, " ")
}
