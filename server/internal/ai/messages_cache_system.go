package ai

import (
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// Share the bounded one-hour cache implementation, never the effort entries.
var systemCacheRejections messagesEffortCache

const cacheField = `(?:system(?:\.0|\[0\])?\.)?cache_control`

var cacheFieldRejected = lazyre.New(`(?i)(?:` +
	`\b(?:unknown|unsupported|unrecognized|unexpected) (?:request )?(?:field|argument|parameter|property)[: ]+['"]?` + cacheField + `\b|` +
	`\b(?:does not support|unsupported) ['"]?` + cacheField + `\b|` +
	`(?:^|[ :'"(])` + cacheField + `['"]?[: ]+(?:is )?(?:not supported|not allowed|unsupported|extra inputs are not permitted|extra fields not permitted)\b)`)
var systemStringRequired = lazyre.New(`(?i)(?:^|[ :'"(])system['"]?[: ]+(?:input )?(?:must be|should be|expected) (?:a )?(?:valid )?string\b`)

// Only an explicit field rejection or a string-only system field warrants a retry.
func messagesRejectsCacheSystem(raw []byte) bool {
	var e extractedMessagesError
	if json.Valid(raw) {
		e.collectObject(raw, 0)
	} else {
		e.errorStrings = []string{string(raw)}
	}
	if e.hasRecognizedCode || e.hasCeiling {
		return false
	}
	param := strings.ToLower(e.param)
	switch param {
	case "", "system", "cache_control", "system.cache_control", "system.0.cache_control", "system[0].cache_control":
	default:
		return false
	}
	for _, d := range e.details {
		var path []string
		for _, part := range d.Loc {
			if name, ok := part.(string); ok && name != "body" {
				path = append(path, name)
			}
		}
		e.detailStrings = append(e.detailStrings, strings.Join(path, ".")+": "+d.Msg)
	}
	rejected := false
	for _, msg := range e.candidates() {
		if isUnrelatedMessages400(strings.ToLower(msg), param) {
			return false
		}
		if strings.HasSuffix(param, "cache_control") {
			switch strings.ToLower(strings.TrimSpace(msg)) {
			case "unknown field", "unsupported parameter", "unrecognized field", "unknown parameter":
				rejected = true
			}
		}
		if param != "" {
			msg = param + ": " + msg
		}
		if cacheFieldRejected.MatchString(msg) || systemStringRequired.MatchString(msg) {
			rejected = true
		}
	}
	return rejected
}
