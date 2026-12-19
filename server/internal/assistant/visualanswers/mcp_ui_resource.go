package visualanswers

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/nwverse/persona/sdk/go/wire"
)

const (
	// MCPUIResourceURIMost bounds the length of an MCP ui:// resource URI.
	MCPUIResourceURIMost = 2048
	// MCPUIResourceBytesDefault is the default body size cap for fetched MCP ui:// resources (512 KiB).
	MCPUIResourceBytesDefault = 512 << 10
	// MCPUIResourceBytesHardMax is the hard ceiling for any MCP ui:// resource body (1 MiB).
	MCPUIResourceBytesHardMax = 1 << 20

	// DefaultMCPUICSP is the strict fail-closed Content-Security-Policy applied to MCP ui:// documents
	// in zero-config single-domain mode.
	DefaultMCPUICSP = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; connect-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'"
)

// The server-recommended execution tiers / lanes for an MCP ui:// resource (validatedMCPUIResource.RecommendedTier).
const (
	mcpUITierNative = "tier_1"
	mcpUITierLane2A = "lane_2a"
	mcpUITierLane2B = "lane_2b"
	mcpUITierLane2C = "lane_2c"
)

var allowedMCPUIMIMETypes = map[string]bool{
	"text/html":        true,
	"image/svg+xml":    true,
	"application/json": true,
	"text/plain":       true,
}

// mcpUIResourceInput is a fetched MCP ui:// resource submitted to server-side proxy validation.
type mcpUIResourceInput struct {
	URI                   string
	MIMEType              string
	Body                  []byte
	DeclaredCSP           string
	MaxBytes              int
	SensitivityContext    viewSensitivityContext
	NativeContainerClient bool
	Lane2BEnabled         bool
	SandboxOriginVerified bool
}

// validatedMCPUIResource is the sanitized metadata and verdict returned by validateMCPUIResource.
type validatedMCPUIResource struct {
	URI             string
	MediaType       string
	CSP             string
	Sensitivity     string
	RecommendedTier string
	SizeBytes       int
}

// ValidateMCPUIRef strictly validates a SEP-1865 MCP ui:// resource URI.
func ValidateMCPUIRef(raw string) error {
	if raw == "" || utf8.RuneCountInString(raw) > MCPUIResourceURIMost {
		return fmt.Errorf("ui:// uri must be 1..%d characters", MCPUIResourceURIMost)
	}
	if strings.IndexFunc(raw, unicode.IsControl) >= 0 || strings.Contains(raw, "\\") {
		return errors.New("ui:// uri must not contain control characters or backslashes")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("ui:// uri invalid: %w", err)
	}
	if !strings.EqualFold(u.Scheme, "ui") {
		return fmt.Errorf("ui:// uri must use the ui scheme, got %q", u.Scheme)
	}
	if u.User != nil {
		return errors.New("ui:// uri must not contain credentials")
	}
	if u.Host == "" {
		return errors.New("ui:// uri requires a server/authority host")
	}
	if u.Fragment != "" || strings.Contains(raw, "#") {
		return errors.New("ui:// uri must not contain a fragment")
	}
	if u.Path == "" || u.Path == "/" {
		return errors.New("ui:// uri requires a non-empty resource path")
	}
	// Reject raw and percent-encoded path traversal segments.
	rawPath := u.EscapedPath()
	for _, seg := range strings.Split(strings.TrimPrefix(rawPath, "/"), "/") {
		decoded, err := url.PathUnescape(seg)
		if err != nil || decoded == ".." || decoded == "." || strings.Contains(decoded, "/") || strings.Contains(decoded, "\\") {
			return errors.New("ui:// uri path must not traverse directories")
		}
	}
	return nil
}

// validateMCPUIResource applies size, MIME, CSP, static-markup, and sensitivity guardrails to an MCP ui:// payload.
func validateMCPUIResource(in mcpUIResourceInput) (*validatedMCPUIResource, error) {
	if err := ValidateMCPUIRef(in.URI); err != nil {
		return nil, err
	}
	limit := in.MaxBytes
	if limit <= 0 {
		limit = MCPUIResourceBytesDefault
	}
	if limit > MCPUIResourceBytesHardMax {
		limit = MCPUIResourceBytesHardMax
	}
	if len(in.Body) == 0 {
		return nil, errors.New("mcp ui resource body is empty")
	}
	if len(in.Body) > limit {
		return nil, fmt.Errorf("mcp ui resource size %d exceeds limit %d bytes", len(in.Body), limit)
	}

	mediaType, params, err := mime.ParseMediaType(strings.TrimSpace(in.MIMEType))
	if err != nil {
		return nil, fmt.Errorf("mcp ui resource invalid mime type %q: %w", in.MIMEType, err)
	}
	mediaType = strings.ToLower(mediaType)
	if !allowedMCPUIMIMETypes[mediaType] {
		return nil, fmt.Errorf("mcp ui resource mime type %q is not allowlisted", mediaType)
	}
	if profile := strings.ToLower(params["profile"]); profile != "" && profile != "mcp-app" {
		return nil, fmt.Errorf("mcp ui resource unsupported mime profile %q", profile)
	}

	if mediaType == "text/html" {
		if err := checkMCPHTMLStaticSafety(in.Body); err != nil {
			return nil, err
		}
	}

	sensitivity := classifyViewSensitivity(in.SensitivityContext)

	csp := DefaultMCPUICSP
	if strings.TrimSpace(in.DeclaredCSP) != "" {
		if err := validateMCPUICSP(in.DeclaredCSP, sensitivity == wire.ViewSensitivitySensitive || !in.SandboxOriginVerified); err != nil {
			return nil, err
		}
		csp = strings.TrimSpace(in.DeclaredCSP)
	}

	tier := mcpUITierLane2A
	switch {
	case in.NativeContainerClient:
		tier = mcpUITierNative
	case in.SandboxOriginVerified:
		tier = mcpUITierLane2C
	case sensitivity == wire.ViewSensitivityNonSensitive && in.Lane2BEnabled:
		tier = mcpUITierLane2B
	default:
		tier = mcpUITierLane2A
	}

	return &validatedMCPUIResource{
		URI:             in.URI,
		MediaType:       mediaType,
		CSP:             csp,
		Sensitivity:     sensitivity,
		RecommendedTier: tier,
		SizeBytes:       len(in.Body),
	}, nil
}

func checkMCPHTMLStaticSafety(body []byte) error {
	z := html.NewTokenizer(bytes.NewReader(body))
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			if errors.Is(z.Err(), io.EOF) {
				return nil
			}
			return fmt.Errorf("mcp ui html parse error: %w", z.Err())
		case html.StartTagToken, html.SelfClosingTagToken:
			nameBytes, hasAttr := z.TagName()
			tag := string(nameBytes)
			if tag == "base" {
				return errors.New("mcp ui html must not include a <base> tag")
			}
			if tag == "meta" && hasAttr {
				for {
					kBytes, vBytes, more := z.TagAttr()
					if string(kBytes) == "http-equiv" && strings.EqualFold(strings.TrimSpace(string(vBytes)), "refresh") {
						return errors.New("mcp ui html must not include meta refresh redirects")
					}
					if !more {
						break
					}
				}
			}
		}
	}
}

type mcpCSPSourcePolicy struct {
	allowInline    bool
	allowNonceHash bool
	allowDataBlob  bool
	allowWSS       bool
}

var mcpCSPSourceDirectives = map[string]mcpCSPSourcePolicy{
	"default-src":      {allowWSS: true},
	"script-src":       {allowInline: true, allowNonceHash: true},
	"script-src-elem":  {allowInline: true, allowNonceHash: true},
	"script-src-attr":  {allowInline: true},
	"style-src":        {allowInline: true, allowNonceHash: true, allowDataBlob: true},
	"style-src-elem":   {allowInline: true, allowNonceHash: true, allowDataBlob: true},
	"style-src-attr":   {allowInline: true},
	"img-src":          {allowDataBlob: true},
	"font-src":         {allowDataBlob: true},
	"media-src":        {allowDataBlob: true},
	"connect-src":      {allowWSS: true},
	"frame-src":        {},
	"child-src":        {},
	"worker-src":       {},
	"manifest-src":     {},
	"object-src":       {},
	"prefetch-src":     {},
	"fenced-frame-src": {},
	"form-action":      {},
	"base-uri":         {},
	"frame-ancestors":  {},
	"navigate-to":      {},
}

var mcpCSPReportDirectives = map[string]bool{
	"report-uri": true,
	"report-to":  true,
}

func validateMCPUICSP(csp string, strictOffline bool) error {
	if strings.IndexFunc(csp, unicode.IsControl) >= 0 {
		return errors.New("mcp ui csp must not contain control characters")
	}
	if strings.Contains(csp, ",") {
		return errors.New("mcp ui csp must not contain comma-separated policies")
	}
	low := strings.ToLower(csp)
	for _, bad := range []string{"unsafe-eval", "wasm-unsafe-eval"} {
		if strings.Contains(low, bad) {
			return fmt.Errorf("mcp ui csp forbids %q", bad)
		}
	}
	directives := map[string][]string{}
	for _, part := range strings.Split(low, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		fields := strings.Fields(part)
		name := fields[0]
		tokens := fields[1:]
		if _, dup := directives[name]; dup {
			return fmt.Errorf("mcp ui csp forbids duplicate directive %q", name)
		}
		if len(tokens) == 0 {
			return fmt.Errorf("mcp ui csp directive %s requires at least one source", name)
		}
		_, isSource := mcpCSPSourceDirectives[name]
		isReport := mcpCSPReportDirectives[name]
		if !isSource && !isReport {
			return fmt.Errorf("mcp ui csp forbids unknown directive %q", name)
		}
		directives[name] = tokens
	}
	if _, ok := directives["default-src"]; !ok {
		return errors.New("mcp ui csp must declare default-src")
	}
	for name, tokens := range directives {
		if mcpCSPReportDirectives[name] {
			if strictOffline {
				return fmt.Errorf("mcp ui csp forbids reporting directive %s in strict offline mode", name)
			}
			if err := validateMCPUICSPReportDirective(name, tokens); err != nil {
				return err
			}
			continue
		}
		spec := mcpCSPSourceDirectives[name]
		if err := validateMCPUICSPSourceDirective(name, tokens, spec, strictOffline); err != nil {
			return err
		}
	}
	return nil
}

func validateMCPUICSPReportDirective(name string, tokens []string) error {
	switch name {
	case "report-uri":
		for _, tok := range tokens {
			if !isValidCSPOrigin(tok, false) {
				return fmt.Errorf("mcp ui csp directive %s forbids source %q", name, tok)
			}
		}
		return nil
	case "report-to":
		if len(tokens) != 1 || !isValidCSPToken(tokens[0]) {
			return fmt.Errorf("mcp ui csp directive %s requires a single safe endpoint token", name)
		}
		return nil
	default:
		return fmt.Errorf("mcp ui csp forbids unknown directive %q", name)
	}
}

func validateMCPUICSPSourceDirective(name string, tokens []string, spec mcpCSPSourcePolicy, strictOffline bool) error {
	if slices.Contains(tokens, "'none'") && len(tokens) > 1 {
		return fmt.Errorf("mcp ui csp directive %s must not combine 'none' with other sources", name)
	}
	for _, tok := range tokens {
		switch {
		case tok == "'none'":
			continue
		case tok == "'unsafe-inline'":
			if !spec.allowInline {
				return fmt.Errorf("mcp ui csp directive %s forbids %q", name, tok)
			}
		case isValidCSPNonceOrHash(tok):
			if !spec.allowNonceHash {
				return fmt.Errorf("mcp ui csp directive %s forbids nonce/hash source %q", name, tok)
			}
		case tok == "data:" || tok == "blob:":
			if !spec.allowDataBlob {
				return fmt.Errorf("mcp ui csp directive %s forbids scheme source %q", name, tok)
			}
		case tok == "'self'":
			if strictOffline {
				return fmt.Errorf("mcp ui csp directive %s forbids 'self' in strict offline mode", name)
			}
		case isValidCSPOrigin(tok, spec.allowWSS):
			if strictOffline {
				return fmt.Errorf("mcp ui csp directive %s forbids network origin %q in strict offline mode", name, tok)
			}
		default:
			return fmt.Errorf("mcp ui csp directive %s forbids source %q", name, tok)
		}
	}
	return nil
}

func isValidCSPNonceOrHash(tok string) bool {
	if len(tok) < 4 || tok[0] != '\'' || tok[len(tok)-1] != '\'' {
		return false
	}
	inner := tok[1 : len(tok)-1]
	var payload string
	for _, prefix := range []string{"nonce-", "sha256-", "sha384-", "sha512-"} {
		if strings.HasPrefix(inner, prefix) {
			payload = strings.TrimPrefix(inner, prefix)
			break
		}
	}
	if payload == "" {
		return false
	}
	for _, r := range payload {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '+' || r == '/' || r == '=' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func isValidCSPOrigin(tok string, allowWSS bool) bool {
	if strings.Contains(tok, "*") {
		return false
	}
	if !strings.HasPrefix(tok, "https://") && !(allowWSS && strings.HasPrefix(tok, "wss://")) {
		return false
	}
	u, err := url.Parse(tok)
	if err != nil {
		return false
	}
	if u.User != nil || u.Host == "" || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return true
}

func isValidCSPToken(tok string) bool {
	if tok == "" {
		return false
	}
	for _, r := range tok {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}
