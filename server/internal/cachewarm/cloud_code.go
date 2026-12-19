package cachewarm

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// CloudCodeAdapter preserves the implicit cache prefix and uses a one-token JSON replay.
type CloudCodeAdapter struct{}

func (CloudCodeAdapter) Match(method, path string) bool {
	return method == http.MethodPost && strings.HasSuffix(path, "/v1internal:streamGenerateContent")
}
func (CloudCodeAdapter) session(body []byte) string {
	var r struct {
		Request struct {
			SessionID string `json:"sessionId"`
		} `json:"request"`
	}
	_ = json.Unmarshal(body, &r)
	return r.Request.SessionID
}
func (CloudCodeAdapter) settings(body []byte, p *assistantwire.CacheKeepalive) replaySettings {
	var r struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(body, &r)
	minutes := p.CloudCode.IntervalMinutes
	if minutes == 0 {
		minutes = 45
	}
	if strings.Contains(strings.ToLower(r.Model), "flash") {
		minutes = p.CloudCode.FastIntervalMinutes
		if minutes == 0 {
			minutes = 3
		}
	}
	floor := p.CloudCode.MinContextTokens
	if floor == 0 {
		floor = 50000
	}
	return replaySettings{interval: time.Duration(minutes) * time.Minute, minContext: floor, passiveAuth: true}
}
func (CloudCodeAdapter) replay(body []byte, target string) ([]byte, string, error) {
	fields, err := objectFields(body)
	if err != nil {
		return nil, "", err
	}
	request, ok := fields["request"]
	if !ok {
		return nil, "", errors.New("missing request")
	}
	nested, err := objectFields(request.value)
	if err != nil {
		return nil, "", err
	}
	config := []byte("{}")
	if f, ok := nested["generationConfig"]; ok {
		config = f.value
	}
	config, err = replaceField(config, "maxOutputTokens", []byte("1"))
	if err != nil {
		return nil, "", err
	}
	value, err := replaceField(request.value, "generationConfig", config)
	if err != nil {
		return nil, "", err
	}
	out, err := replaceField(body, "request", value)
	if err != nil {
		return nil, "", err
	}
	key := make([]byte, 16)
	if _, err = rand.Read(key); err != nil {
		return nil, "", err
	}
	id, _ := json.Marshal(hex.EncodeToString(key))
	out, err = replaceField(out, "requestId", id)
	if err != nil {
		return nil, "", err
	}
	u, err := url.Parse(target)
	if err != nil {
		return nil, "", err
	}
	if !strings.HasSuffix(u.Path, "/v1internal:streamGenerateContent") {
		return nil, "", errors.New("unsupported endpoint")
	}
	u.Path = strings.TrimSuffix(u.Path, ":streamGenerateContent") + ":generateContent"
	u.RawPath = ""
	q := u.Query()
	q.Del("alt")
	u.RawQuery = q.Encode()
	return out, u.String(), nil
}
func (CloudCodeAdapter) usage(data []byte, _ bool) (string, tokenUsage, bool) {
	type usage struct {
		Cached int `json:"cachedContentTokenCount"`
		Prompt int `json:"promptTokenCount"`
		Output int `json:"candidatesTokenCount"`
	}
	var r struct {
		Usage    *usage `json:"usageMetadata"`
		Response struct {
			Usage *usage `json:"usageMetadata"`
		} `json:"response"`
	}
	if json.Unmarshal(data, &r) != nil {
		return "", tokenUsage{}, false
	}
	u := r.Usage
	if u == nil {
		u = r.Response.Usage
	}
	if u == nil || u.Prompt <= 0 || u.Cached < 0 {
		return "", tokenUsage{}, false
	}
	return "", tokenUsage{CacheRead: u.Cached, Prompt: u.Prompt, Output: u.Output}, true
}

// Splice values rather than marshal RawMessage: marshaling rewrites prefix whitespace.
type jsonField struct {
	start, end int
	value      json.RawMessage
}

func objectFields(body []byte) (map[string]jsonField, error) {
	d := json.NewDecoder(bytes.NewReader(body))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return nil, errors.New("invalid object")
	}
	fields := map[string]jsonField{}
	for d.More() {
		token, err = d.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok {
			return nil, errors.New("invalid key")
		}
		if _, ok := fields[key]; ok {
			return nil, errors.New("duplicate key")
		}
		var value json.RawMessage
		if err = d.Decode(&value); err != nil {
			return nil, err
		}
		end := int(d.InputOffset())
		fields[key] = jsonField{end - len(value), end, value}
	}
	if _, err = d.Token(); err != nil {
		return nil, err
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, errors.New("trailing input")
	}
	return fields, nil
}
func replaceField(body []byte, key string, value []byte) ([]byte, error) {
	fields, err := objectFields(body)
	if err != nil {
		return nil, err
	}
	f, ok := fields[key]
	if !ok {
		end := bytes.LastIndexByte(body, '}')
		f = jsonField{start: end, end: end}
		name, _ := json.Marshal(key)
		prefix := append(name, ':')
		if len(fields) > 0 {
			prefix = append([]byte{','}, prefix...)
		}
		value = append(prefix, value...)
	}
	out := append([]byte{}, body[:f.start]...)
	out = append(out, value...)
	return append(out, body[f.end:]...), nil
}
