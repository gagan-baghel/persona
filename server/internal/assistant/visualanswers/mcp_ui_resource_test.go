package visualanswers

import (
	"bytes"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestValidateMCPUIRef(t *testing.T) {
	for _, good := range []string{
		"ui://chart-server/views/roofline.html",
		"ui://demo.mcp/app/index?theme=dark",
	} {
		if err := ValidateMCPUIRef(good); err != nil {
			t.Errorf("ValidateMCPUIRef(%q) failed: %v", good, err)
		}
	}
	for _, bad := range []string{
		"",
		"https://example.com/app.html",
		"ui://user:pass@server/app.html",
		"ui://server/",
		"ui://server/../secret",
		"ui://server/%2e%2e/secret",
		"ui://server/app.html#frag",
		"ui://server/app\n.html",
		"ui://server/a\\b",
	} {
		if err := ValidateMCPUIRef(bad); err == nil {
			t.Errorf("ValidateMCPUIRef(%q) succeeded, want error", bad)
		}
	}
}

func TestValidateMCPUIResourceGuardrailsAndTiers(t *testing.T) {
	body := []byte("<!doctype html><html><body><div>Roofline</div></body></html>")

	// 1. Default unclassified context -> fail-closed sensitive -> Lane 2A even if Lane 2B flag is on.
	res, err := validateMCPUIResource(mcpUIResourceInput{
		URI:           "ui://calc/roofline.html",
		MIMEType:      "text/html; profile=mcp-app; charset=utf-8",
		Body:          body,
		Lane2BEnabled: true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Sensitivity != wire.ViewSensitivitySensitive || res.RecommendedTier != mcpUITierLane2A {
		t.Fatalf("expected sensitive/lane_2a, got %+v", res)
	}

	// 2. Explicitly non-sensitive + Lane 2B enabled -> Lane 2B.
	res, err = validateMCPUIResource(mcpUIResourceInput{
		URI:                "ui://calc/roofline.html",
		MIMEType:           "text/html",
		Body:               body,
		Lane2BEnabled:      true,
		SensitivityContext: viewSensitivityContext{ExplicitlyClassified: true, Channel: "chat"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Sensitivity != wire.ViewSensitivityNonSensitive || res.RecommendedTier != mcpUITierLane2B {
		t.Fatalf("expected non_sensitive/lane_2b, got %+v", res)
	}

	// 3. Verified sandbox_origin -> Lane 2C.
	res, err = validateMCPUIResource(mcpUIResourceInput{
		URI:                   "ui://calc/roofline.html",
		MIMEType:              "text/html",
		Body:                  body,
		SandboxOriginVerified: true,
		SensitivityContext:    viewSensitivityContext{ExplicitlyClassified: true, Channel: "chat"},
	})
	if err != nil || res.RecommendedTier != mcpUITierLane2C {
		t.Fatalf("expected lane_2c, got res=%+v err=%v", res, err)
	}

	// 4. Native container client (Electron/iOS/Android/Harmony) -> Tier 1.
	res, err = validateMCPUIResource(mcpUIResourceInput{
		URI:                   "ui://calc/roofline.html",
		MIMEType:              "text/html",
		Body:                  body,
		NativeContainerClient: true,
	})
	if err != nil || res.RecommendedTier != mcpUITierNative {
		t.Fatalf("expected tier_1, got res=%+v err=%v", res, err)
	}

	// 5. Reject oversized payload, forbidden MIME, meta refresh, <base>, and weak CSP.
	if _, err := validateMCPUIResource(mcpUIResourceInput{
		URI: "ui://calc/big.html", MIMEType: "text/html", Body: bytes.Repeat([]byte("a"), MCPUIResourceBytesDefault+1),
	}); err == nil {
		t.Fatal("expected oversized resource to be rejected")
	}
	if _, err := validateMCPUIResource(mcpUIResourceInput{
		URI: "ui://calc/app.js", MIMEType: "application/javascript", Body: []byte("alert(1)"),
	}); err == nil {
		t.Fatal("expected application/javascript MIME to be rejected")
	}
	if _, err := validateMCPUIResource(mcpUIResourceInput{
		URI: "ui://calc/redir.html", MIMEType: "text/html", Body: []byte(`<meta http-equiv="refresh" content="0;url=https://evil.example">`),
	}); err == nil {
		t.Fatal("expected meta refresh HTML to be rejected")
	}
	if _, err := validateMCPUIResource(mcpUIResourceInput{
		URI: "ui://calc/base.html", MIMEType: "text/html", Body: []byte(`<base href="https://evil.example/">`),
	}); err == nil {
		t.Fatal("expected <base> tag HTML to be rejected")
	}
	if _, err := validateMCPUIResource(mcpUIResourceInput{
		URI: "ui://calc/weak.html", MIMEType: "text/html", Body: body,
		DeclaredCSP: "default-src 'none'; script-src 'unsafe-eval'",
	}); err == nil {
		t.Fatal("expected unsafe-eval CSP to be rejected")
	}
	if _, err := validateMCPUIResource(mcpUIResourceInput{
		URI: "ui://calc/net.html", MIMEType: "text/html", Body: body,
		DeclaredCSP: "default-src 'none'; connect-src https://api.example.com",
	}); err == nil {
		t.Fatal("expected external connect-src in strict offline mode to be rejected")
	}
}

func TestValidateMCPUICSPStrictnessAndPrecedence(t *testing.T) {
	body := []byte("<!doctype html><html><body><div>CSP test</div></body></html>")

	// DefaultMCPUICSP and safe offline policies must pass strict offline validation.
	for _, validOffline := range []string{
		DefaultMCPUICSP,
		"default-src 'none'; script-src 'unsafe-inline'; script-src-elem 'nonce-AbCd1234=='; script-src-attr 'none'; style-src 'unsafe-inline'; style-src-elem 'sha256-aBcDeF012345='; style-src-attr 'unsafe-inline'; img-src data: blob:; font-src data:; media-src blob:; connect-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'; object-src 'none'",
	} {
		if _, err := validateMCPUIResource(mcpUIResourceInput{
			URI:         "ui://calc/ok.html",
			MIMEType:    "text/html",
			Body:        body,
			DeclaredCSP: validOffline,
		}); err != nil {
			t.Errorf("valid strict-offline CSP rejected (%q): %v", validOffline, err)
		}
	}

	// Duplicate directives, *-elem/*-attr, fetch/navigation/report network bypasses,
	// schemeless host sources, comma policy splitting, and unknown directives must all be rejected in strict offline mode.
	strictRejected := []struct {
		name string
		csp  string
	}{
		{"duplicate_script_src_first_wins_bypass", "default-src 'none'; script-src https://evil.example; script-src 'none'"},
		{"duplicate_case_insensitive", "default-src 'none'; Script-Src 'unsafe-inline'; script-src 'none'"},
		{"duplicate_default_src", "default-src 'none'; default-src 'none'"},
		{"script_src_elem_external", "default-src 'none'; script-src 'none'; script-src-elem https://evil.example"},
		{"script_src_elem_schemeless_host", "default-src 'none'; script-src-elem evil.example"},
		{"script_src_elem_data_scheme", "default-src 'none'; script-src-elem data:"},
		{"script_src_attr_external", "default-src 'none'; script-src-attr https://evil.example"},
		{"style_src_elem_external", "default-src 'none'; style-src-elem https://evil.example"},
		{"style_src_attr_external", "default-src 'none'; style-src-attr https://evil.example"},
		{"img_src_external", "default-src 'none'; img-src data: https://evil.example"},
		{"img_src_schemeless_host", "default-src 'none'; img-src evil.example"},
		{"font_src_external", "default-src 'none'; font-src https://evil.example"},
		{"media_src_external", "default-src 'none'; media-src https://evil.example"},
		{"frame_src_external", "default-src 'none'; frame-src https://evil.example"},
		{"child_src_external", "default-src 'none'; child-src https://evil.example"},
		{"worker_src_external", "default-src 'none'; worker-src https://evil.example"},
		{"manifest_src_external", "default-src 'none'; manifest-src https://evil.example"},
		{"object_src_external", "default-src 'none'; object-src https://evil.example"},
		{"form_action_external", "default-src 'none'; form-action https://evil.example"},
		{"base_uri_external", "default-src 'none'; base-uri https://evil.example"},
		{"navigate_to_external", "default-src 'none'; navigate-to https://evil.example"},
		{"report_uri_offline", "default-src 'none'; report-uri https://evil.example/csp"},
		{"report_to_offline", "default-src 'none'; report-to csp-endpoint"},
		{"self_in_strict_offline", "default-src 'none'; connect-src 'self'"},
		{"unknown_directive_fail_closed", "default-src 'none'; x-future-src https://evil.example"},
		{"comma_multi_policy_bypass", "default-src 'none', script-src https://evil.example"},
		{"empty_directive_value", "default-src 'none'; script-src;"},
		{"none_combined_with_other", "default-src 'none' 'unsafe-inline'"},
	}
	for _, tc := range strictRejected {
		t.Run("strict/"+tc.name, func(t *testing.T) {
			if _, err := validateMCPUIResource(mcpUIResourceInput{
				URI:         "ui://calc/bad.html",
				MIMEType:    "text/html",
				Body:        body,
				DeclaredCSP: tc.csp,
			}); err == nil {
				t.Fatalf("expected CSP %q to be rejected in strict offline mode", tc.csp)
			}
		})
	}

	// Non-strict verified sandbox_origin + non_sensitive (Lane 2C) permits explicit https origins,
	// while still rejecting duplicates, wildcards, http://, schemeless hosts, and unknown directives.
	lane2CBase := mcpUIResourceInput{
		URI:                   "ui://calc/lane2c.html",
		MIMEType:              "text/html",
		Body:                  body,
		SandboxOriginVerified: true,
		SensitivityContext:    viewSensitivityContext{ExplicitlyClassified: true, Channel: "chat"},
	}
	ok2C := lane2CBase
	ok2C.DeclaredCSP = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: https://cdn.example.com; connect-src https://api.example.com; frame-ancestors 'none'"
	if _, err := validateMCPUIResource(ok2C); err != nil {
		t.Fatalf("expected explicit https origins to pass verified Lane 2C CSP: %v", err)
	}

	for _, bad2C := range []string{
		"default-src 'none'; script-src https://evil.example; script-src 'none'",
		"default-src 'none'; script-src-elem *",
		"default-src 'none'; script-src-elem https://*.evil.example",
		"default-src 'none'; connect-src http://insecure.example",
		"default-src 'none'; img-src evil.example",
		"default-src 'none'; unknown-dir 'none'",
	} {
		in := lane2CBase
		in.DeclaredCSP = bad2C
		if _, err := validateMCPUIResource(in); err == nil {
			t.Errorf("expected Lane 2C CSP %q to be rejected", bad2C)
		}
	}
}

func TestCheckMCPHTMLStaticSafetyWhitespaceAndSeparatorVariants(t *testing.T) {
	// Benign HTML mentioning "base" or "refresh" in plain text must pass.
	benign := []byte(`<!doctype html><html><head><meta charset="utf-8"></head><body><p>base knowledge &amp; refresh rate</p></body></html>`)
	if _, err := validateMCPUIResource(mcpUIResourceInput{
		URI: "ui://calc/benign.html", MIMEType: "text/html", Body: benign,
	}); err != nil {
		t.Fatalf("expected benign HTML to pass static safety: %v", err)
	}

	bypassBodies := []struct {
		name string
		html string
	}{
		{"meta_refresh_spaces_around_eq", `<html><head><meta http-equiv = "refresh" content="0;url=https://evil.example"></head></html>`},
		{"meta_refresh_newline_tab_single_quotes", "<html><head><meta http-equiv\n=\t'Refresh' content=\"0;url=https://evil.example\"></head></html>"},
		{"meta_refresh_slash_separator", `<html><head><meta/http-equiv=refresh content="0;url=https://evil.example"></head></html>`},
		{"meta_refresh_padded_value", `<html><head><META HTTP-EQUIV="  refresh  " CONTENT="0;url=https://evil.example"></head></html>`},
		{"meta_refresh_html_entity", `<html><head><meta http-equiv="&#x72;efresh" content="0;url=https://evil.example"></head></html>`},
		{"base_slash_separator", `<html><head><base/href="https://evil.example/"></head></html>`},
		{"base_cr_separator", "<html><head><base\rhref=\"https://evil.example/\"></head></html>"},
		{"base_tab_separator", "<html><head><base\thref=\"https://evil.example/\"></head></html>"},
		{"base_formfeed_separator", "<html><head><base\fhref=\"https://evil.example/\"></head></html>"},
		{"base_self_closing_upper", `<html><head><BASE HREF="https://evil.example/"/></head></html>`},
		{"base_bare_tag", `<html><head><base></head></html>`},
	}
	for _, tc := range bypassBodies {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := validateMCPUIResource(mcpUIResourceInput{
				URI: "ui://calc/bypass.html", MIMEType: "text/html", Body: []byte(tc.html),
			}); err == nil {
				t.Fatalf("expected HTML bypass variant %q to be rejected", tc.html)
			}
		})
	}
}
