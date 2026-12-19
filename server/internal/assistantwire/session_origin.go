package assistantwire

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/proto"
)

// NormalizeSubagentStart validates and normalizes optional subagent start provenance fields on POST /api/v1/sessions.
func NormalizeSubagentStart(isFullOrExt, isResume bool, isSubagent *bool, parentSessionID, parentMachineID, subagentOrigin *string, parent string) (hasSubagent bool, status int, err error) {
	*parentSessionID = strings.TrimSpace(*parentSessionID)
	*parentMachineID = strings.TrimSpace(*parentMachineID)
	*subagentOrigin = strings.TrimSpace(*subagentOrigin)
	hasSubagent = *isSubagent || *parentSessionID != "" || *parentMachineID != "" || *subagentOrigin != ""
	if !hasSubagent {
		return false, 0, nil
	}
	if isResume {
		return false, http.StatusBadRequest, errors.New("subagent provenance requires a new session")
	}
	if !isFullOrExt {
		return false, http.StatusForbidden, errors.New("this role cannot set subagent provenance")
	}
	if *parentSessionID == "" && parent != "" {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(parent), "session:"); ok {
			if pm, ps, ok := strings.Cut(rest, "/"); ok && pm != "" && ps != "" {
				*parentSessionID = ps
				*parentMachineID = cmp.Or(*parentMachineID, pm)
			}
		}
	}
	if err := ValidateSubagentStartField(*parentSessionID, 256, "parent_session_id"); err != nil {
		return false, http.StatusBadRequest, err
	}
	if err := ValidateSubagentStartField(*parentMachineID, 128, "parent_machine_id"); err != nil {
		return false, http.StatusBadRequest, err
	}
	*subagentOrigin = cmp.Or(*subagentOrigin, proto.SubagentOriginDispatch)
	switch *subagentOrigin {
	case proto.SubagentOriginDispatch, proto.SubagentOriginSpawned, proto.SubagentOriginA2A, proto.SubagentOriginRuntime, proto.SubagentOriginNative:
	default:
		return false, http.StatusBadRequest, fmt.Errorf("unsupported subagent_origin %q", *subagentOrigin)
	}
	*isSubagent = true
	return true, 0, nil
}

// ValidateSubagentStartField validates a bounded opaque identifier sent on POST /api/v1/sessions.
func ValidateSubagentStartField(v string, maxLen int, name string) error {
	if len(v) > maxLen {
		return fmt.Errorf("%s is too long", name)
	}
	for _, r := range v {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return fmt.Errorf("invalid %s", name)
		}
	}
	return nil
}

// ValidateSessionStartOrigin validates and resolves the verified direct-session origin on
// POST /api/v1/sessions. Only extension-authenticated starts may record an origin, and origin_ref
// is always bound to the authenticated extension identity rather than client input.
func ValidateSessionStartOrigin(isExtension bool, ext, requestedOrigin, requestedPurpose string, isResume bool) (origin, originRef string, status int, err error) {
	req := strings.TrimSpace(requestedOrigin)
	purpose := strings.TrimSpace(requestedPurpose)
	if !isExtension {
		if req != "" {
			return "", "", http.StatusForbidden, errors.New("only extensions may set session origin")
		}
		return "", "", 0, nil
	}
	ext = strings.TrimSpace(ext)
	if ext == "" {
		return "", "", http.StatusForbidden, errors.New("extension identity is required")
	}
	if isResume {
		if req != "" {
			return "", "", http.StatusBadRequest, errors.New("session origin requires a new session")
		}
		return "", "", 0, nil
	}
	switch req {
	case "":
		if purpose == "lark.agent" {
			origin = "lark_agent"
		} else {
			origin = "extension"
		}
	case "extension", "lark_agent", "channel":
		origin = req
	default:
		return "", "", http.StatusBadRequest, fmt.Errorf("unsupported session origin %q", req)
	}
	return origin, ext, 0, nil
}
