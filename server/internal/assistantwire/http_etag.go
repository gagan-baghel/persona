package assistantwire

import "strings"

// WeakETagMatches reports whether the If-None-Match header values name tag by weak comparison or use "*".
func WeakETagMatches(values []string, tag string) bool {
	opaque := strings.TrimPrefix(tag, "W/")
	for _, value := range values {
		start, quoted := 0, false
		for i := range len(value) {
			switch value[i] {
			case '"':
				quoted = !quoted
			case ',':
				if quoted {
					continue
				}
				if weakETagMatch(value[start:i], opaque) {
					return true
				}
				start = i + 1
			}
		}
		if weakETagMatch(value[start:], opaque) {
			return true
		}
	}
	return false
}

func weakETagMatch(candidate, opaque string) bool {
	candidate = strings.TrimSpace(candidate)
	return candidate == "*" || strings.TrimPrefix(candidate, "W/") == opaque
}
