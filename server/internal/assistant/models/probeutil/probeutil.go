// Package probeutil holds pure URL normalization and error-message parsing helpers for provider probes.
//
//persona:layer library
package probeutil

import (
	"bytes"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// CanonicalProbeURL reports whether raw is an http(s) URL with no duplicate internal slashes in its path.
func CanonicalProbeURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Opaque != "" {
		return false
	}
	authority := strings.Index(raw, "//")
	if authority < 0 {
		return false
	}
	authority += len("//")
	slash := strings.IndexByte(raw[authority:], '/')
	if slash < 0 {
		return true
	}
	return !strings.Contains(raw[authority+slash:], "//")
}

// SameProbeGateway reports whether a probe's base_url override still points to stored's canonical gateway.
func SameProbeGateway(stored proto.ManagedLauncher, override, reqAPI string, reqAgent *string) bool {
	b := strings.TrimRight(strings.TrimSpace(override), "/")
	if !CanonicalProbeURL(b) {
		return false
	}
	launch := strings.TrimRight(strings.TrimSpace(stored.LaunchBaseURL()), "/")
	if b == launch {
		return true
	}
	eff := stored
	if reqAPI != "" {
		eff.API = reqAPI
	}
	if reqAgent != nil {
		eff.Agent = strings.TrimSpace(*reqAgent)
	}
	u, err := url.Parse(launch)
	if err != nil || u.Host == "" || u.Opaque != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if !strings.HasSuffix(launch, "/v1") && (stored.MessagesBase() || eff.MessagesBase()) {
		return b == launch+"/v1"
	}
	if eff.MessagesBase() && strings.HasSuffix(launch, "/v1") {
		return b == strings.TrimSuffix(launch, "/v1")
	}
	return false
}

// OfficialDeepSeekURL parses base when it is one of the official DeepSeek API bases.
func OfficialDeepSeekURL(base string) (*url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(!strings.EqualFold(u.Host, "api.deepseek.com") && !strings.EqualFold(u.Host, "api.deepseek.com:443")) {
		return nil, false
	}
	switch u.EscapedPath() {
	case "", "/v1", "/anthropic", "/anthropic/v1":
		return u, true
	}
	return nil, false
}

// GatewayMessage extracts a concise error message from a gateway's JSON or plain-text response body.
func GatewayMessage(raw []byte) string {
	var body struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(raw, &body) == nil {
		var e struct {
			Message string          `json:"message"`
			Error   json.RawMessage `json:"error"`
		}
		if json.Unmarshal(body.Error, &e) == nil {
			var deeper struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(e.Error, &deeper) == nil && deeper.Message != "" {
				return deeper.Message
			}
			var deeperText string
			if json.Unmarshal(e.Error, &deeperText) == nil && deeperText != "" {
				return deeperText
			}
			if e.Message != "" {
				return e.Message
			}
		}
		var s string
		switch {
		case json.Unmarshal(body.Error, &s) == nil && s != "":
			return s
		case body.Message != "":
			return body.Message
		}
	}
	return textfmt.Clip(textfmt.OneLine(string(raw)), 160)
}

// NextModelsPageQuery parses pagination metadata from one models-list response page.
// It returns (nextQuery, errKey, hasMore), where errKey is "models_pagination" or "models_unreadable" on failure.
func NextModelsPageQuery(modelsEndpoint string, raw []byte) (url.Values, string, bool) {
	var meta struct {
		HasMore            bool            `json:"has_more"`
		LastID             string          `json:"last_id"`
		Next               json.RawMessage `json:"next"`
		NextCursor         string          `json:"next_cursor"`
		NextPage           json.RawMessage `json:"next_page"`
		NextPageToken      string          `json:"next_page_token"`
		NextPageTokenCamel string          `json:"nextPageToken"`
		Links              json.RawMessage `json:"links"`
		Error              json.RawMessage `json:"error"`
	}
	if len(bytes.TrimSpace(raw)) > 0 && bytes.TrimSpace(raw)[0] == '{' {
		if err := json.Unmarshal(raw, &meta); err != nil {
			return nil, "models_pagination", false
		}
		if e := string(meta.Error); e != "" && e != "null" && e != `""` && e != "false" {
			return nil, "models_unreadable", false
		}
	}
	query := url.Values{}
	var nextPage string
	if len(meta.NextPage) > 0 && string(meta.NextPage) != "null" {
		if json.Unmarshal(meta.NextPage, &nextPage) != nil {
			var n json.Number
			if json.Unmarshal(meta.NextPage, &n) != nil {
				return nil, "models_pagination", false
			}
			nextPage = n.String()
		}
	}
	var next string
	if len(meta.Next) > 0 && string(meta.Next) != "null" {
		if json.Unmarshal(meta.Next, &next) != nil {
			var n json.Number
			if json.Unmarshal(meta.Next, &n) != nil {
				return nil, "models_pagination", false
			}
			if nextPage == "" {
				nextPage = n.String()
			}
		}
	}
	if next == "" && len(meta.Links) > 0 {
		var links struct {
			Next string `json:"next"`
		}
		if json.Unmarshal(meta.Links, &links) == nil {
			next = links.Next
		}
	}
	switch {
	case meta.NextCursor != "":
		query.Set("cursor", meta.NextCursor)
	case meta.NextPageToken != "":
		query.Set("page_token", meta.NextPageToken)
	case meta.NextPageTokenCamel != "":
		query.Set("pageToken", meta.NextPageTokenCamel)
	case nextPage != "":
		query.Set("page", nextPage)
	case next != "":
		base, _ := url.Parse(modelsEndpoint)
		ref, err := url.Parse(next)
		if err != nil {
			return nil, "models_pagination", false
		}
		resolved := base.ResolveReference(ref)
		if resolved.User != nil || resolved.Scheme != base.Scheme || resolved.Host != base.Host || resolved.Path != base.Path || resolved.Fragment != "" || resolved.RawQuery == "" {
			return nil, "models_pagination", false
		}
		query = resolved.Query()
	case meta.HasMore && meta.LastID != "":
		query.Set("after_id", meta.LastID)
	case meta.HasMore:
		return nil, "models_pagination", false
	default:
		return nil, "", false
	}
	return query, "", true
}
