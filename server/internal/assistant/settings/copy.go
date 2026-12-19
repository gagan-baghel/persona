package settings

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Only these booleans travel between assistants. Credentials, approvals and grants, routing and paths,
// identity and avatar, other Labs choices, and free-form text all stay with their owners.
var portableKeys = [...]assistantwire.SettingsCopyKey{
	assistantwire.CopyIdleAutoCompact,
	assistantwire.CopyMainBackgroundFolded,
	assistantwire.CopyMainTasksQuiet,
	assistantwire.CopyRecentTaskChats,
	assistantwire.CopySupervisedTasksQuietUnread,
}

// CopyPreference binds a saved boolean and its resolved value from the existing profile rules.
type CopyPreference struct {
	saved    **bool
	resolved bool
}

func BindCopyPreference(saved **bool, resolved bool) CopyPreference {
	return CopyPreference{saved: saved, resolved: resolved}
}

// CopyPreferences is a snapshot for reads or a mutable profile under its owner's existing write lock.
type CopyPreferences map[assistantwire.SettingsCopyKey]CopyPreference

func (p CopyPreferences) snapshot(manager assistantwire.ManagerID, keys []assistantwire.SettingsCopyKey) ([]assistantwire.SettingsCopyValue, assistantwire.SettingsCopyRevision) {
	digest := sha256.New()
	_, _ = fmt.Fprintln(digest, manager)
	values := make([]assistantwire.SettingsCopyValue, 0, len(keys))
	for _, key := range keys {
		pref := p[key]
		// Include presence so setting an explicit value equal to the default still changes the revision.
		_, _ = fmt.Fprintf(digest, "%s:%t:%t\n", key, *pref.saved != nil, pref.resolved)
		values = append(values, assistantwire.SettingsCopyValue{Key: key, Value: pref.resolved})
	}
	return values, assistantwire.SettingsCopyRevision(hex.EncodeToString(digest.Sum(nil)))
}

func validCopyKey(keys []assistantwire.SettingsCopyKey, key assistantwire.SettingsCopyKey) bool {
	return slices.Contains(portableKeys[:], key) && !slices.Contains(keys, key)
}

type copyHost interface {
	CopyManager() assistantwire.ManagerID
	ReadCopyPreferences(context.Context) (CopyPreferences, error)
	UpdateCopyPreferences(context.Context, func(CopyPreferences) error) error
	CopySettingsChanged(context.Context)
	RelayCopyTarget(context.Context, assistantwire.SettingsCopyRelay) (assistantwire.SettingsCopyOutcome, error)
}

// RequireManager checks that a settings request names its owning manager when required.
func RequireManager(w http.ResponseWriter, r *http.Request, manager string, required bool) bool {
	header := strings.TrimSpace(r.Header.Get(assistantwire.ManagerHeader))
	query := strings.TrimSpace(r.URL.Query().Get(assistantwire.ManagerQuery))
	if header != "" && query != "" && header != query {
		apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-profile.manager_conflict"))
		return false
	}
	target := assistantwire.NamedManager(r)
	if target == "" {
		if !required {
			return true
		}
		apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-profile.manager_required"))
		return false
	}
	if target != manager {
		apierr.Write(w, http.StatusForbidden, i18n.Err("assistant-profile.other_manager"))
		return false
	}
	return true
}

// CopyRoutes registers dry-run and execution on the source manager's ordinary HTTP relay.
func CopyRoutes(handle func(string, http.HandlerFunc), h copyHost) {
	handle(assistantwire.RouteSettingsCopyPreview, copyHTTP(h, false))
	handle(assistantwire.RouteSettingsCopy, copyHTTP(h, true))
}

func copyHTTP(h copyHost, apply bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if r.Header.Get(assistantwire.RoleHeader) != "full" {
			apierr.Write(w, http.StatusForbidden, i18n.Err("http-status.forbidden"))
			return
		}
		source := h.CopyManager()
		if !RequireManager(w, r, string(source), true) {
			return
		}
		var req assistantwire.SettingsCopyRequest
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, assistantwire.SettingsCopyBodyMax))
		if err != nil || jsonv2.Unmarshal(body, &req, jsonv2.RejectUnknownMembers(true)) != nil || !validCopyRequest(req, source, apply) {
			apierr.WriteCode(w, http.StatusBadRequest, assistantwire.CodeBadRequest, i18n.Err("http-status.bad_request"))
			return
		}
		proof := r.Header.Get(assistantwire.SettingsCopyProofHeader)
		if proof == "" {
			apierr.Write(w, http.StatusForbidden, i18n.Err("http-status.forbidden"))
			return
		}
		profile, err := h.ReadCopyPreferences(ctx)
		if err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, i18n.Err("http-status.unavailable"))
			return
		}
		keys := req.Keys
		if len(keys) == 0 {
			keys = portableKeys[:]
		}
		values, revision := profile.snapshot(source, keys)
		if apply && req.SourceRevision != revision {
			apierr.WriteCode(w, http.StatusConflict, "configuration_conflict", i18n.Err("http-status.conflict"))
			return
		}

		out := assistantwire.SettingsCopyResult{Source: source, SourceRevision: revision, SourceValues: values,
			Targets: make([]assistantwire.SettingsCopyTargetResult, len(req.Targets))}
		var workers sync.WaitGroup
		for i, target := range req.Targets {
			workers.Go(func() { out.Targets[i] = relayCopyTarget(ctx, h, proof, target, values, apply) })
		}
		workers.Wait()
		apierr.WriteJSON(w, out)
	}
}

func validCopyRequest(req assistantwire.SettingsCopyRequest, source assistantwire.ManagerID, apply bool) bool {
	if len(req.Targets) == 0 || len(req.Targets) > assistantwire.SettingsCopyMaxTargets || len(req.Keys) > len(portableKeys) ||
		apply != (req.SourceRevision != "") || apply && len(req.Keys) == 0 {
		return false
	}
	for i, key := range req.Keys {
		if !validCopyKey(req.Keys[:i], key) {
			return false
		}
	}
	seen := make(map[assistantwire.ManagerID]struct{}, len(req.Targets))
	for _, target := range req.Targets {
		if _, duplicate := seen[target.Manager]; duplicate || target.Manager == "" || target.Manager == source || !apply && target.Revision != "" {
			return false
		}
		seen[target.Manager] = struct{}{}
	}
	return true
}

func relayCopyTarget(ctx context.Context, h copyHost, proof string, target assistantwire.SettingsCopySelection, values []assistantwire.SettingsCopyValue, apply bool) assistantwire.SettingsCopyTargetResult {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	params := assistantwire.SettingsCopyRelay{Proof: proof, Target: target.Manager,
		Edit: assistantwire.SettingsCopyEdit{Apply: apply, Values: values, Revision: target.Revision}}
	out, err := h.RelayCopyTarget(ctx, params)
	if err != nil || out.Status == "" {
		out = assistantwire.SettingsCopyOutcome{Status: assistantwire.SettingsCopyUnknown}
	}
	return assistantwire.SettingsCopyTargetResult{Manager: target.Manager, SettingsCopyOutcome: out}
}

// These outcomes return from the edit callback before persistence, including a no-op on retry.
var (
	errCopyConflict = errors.New("portable settings changed")
	errCopyNoChange = errors.New("portable settings already match")
)

// CopyTargetHandler previews or applies the edit against the profile owned by the receiving manager.
func CopyTargetHandler(h copyHost) func(context.Context, assistantwire.SettingsCopyEdit) (assistantwire.SettingsCopyOutcome, error) {
	return func(ctx context.Context, edit assistantwire.SettingsCopyEdit) (assistantwire.SettingsCopyOutcome, error) {
		if len(edit.Values) == 0 || len(edit.Values) > len(portableKeys) {
			return assistantwire.SettingsCopyOutcome{Status: assistantwire.SettingsCopyDenied}, nil
		}
		keys := make([]assistantwire.SettingsCopyKey, 0, len(edit.Values))
		for _, value := range edit.Values {
			if !validCopyKey(keys, value.Key) {
				return assistantwire.SettingsCopyOutcome{Status: assistantwire.SettingsCopyDenied}, nil
			}
			keys = append(keys, value.Key)
		}
		manager := h.CopyManager()
		var out assistantwire.SettingsCopyOutcome
		compare := func(profile CopyPreferences) []assistantwire.SettingsCopyValue {
			current, revision := profile.snapshot(manager, keys)
			out = assistantwire.SettingsCopyOutcome{Status: assistantwire.SettingsCopyOK, Revision: revision}
			for i, value := range edit.Values {
				if current[i].Value != value.Value {
					out.ChangedKeys = append(out.ChangedKeys, value.Key)
				}
			}
			return current
		}
		if !edit.Apply {
			profile, err := h.ReadCopyPreferences(ctx)
			if err != nil {
				return assistantwire.SettingsCopyOutcome{Status: assistantwire.SettingsCopyUnknown}, nil
			}
			compare(profile)
			return out, nil
		}
		err := h.UpdateCopyPreferences(ctx, func(profile CopyPreferences) error {
			current := compare(profile)
			if edit.Revision == "" {
				return errCopyConflict
			}
			if len(out.ChangedKeys) == 0 {
				return errCopyNoChange
			}
			if edit.Revision != out.Revision {
				return errCopyConflict
			}
			for i, value := range edit.Values {
				if current[i].Value != value.Value {
					pref := profile[value.Key]
					*pref.saved, pref.resolved = new(value.Value), value.Value
					profile[value.Key] = pref
				}
			}
			_, out.Revision = profile.snapshot(manager, keys)
			return nil
		})
		switch err {
		case errCopyNoChange:
			return out, nil
		case errCopyConflict:
			return assistantwire.SettingsCopyOutcome{Status: assistantwire.SettingsCopyConflict}, nil
		case nil:
			h.CopySettingsChanged(ctx)
			return out, nil
		default:
			return assistantwire.SettingsCopyOutcome{Status: assistantwire.SettingsCopyUnknown}, nil
		}
	}
}

// Labs preferences share the same unset, off and on JSON states for both Settings v2 and Tasks Kernel.
const (
	LabsUnset uint8 = iota
	LabsOff
	LabsOn
)

func MarshalLabsPreference(state uint8) ([]byte, error) {
	switch state {
	case LabsUnset:
		return []byte("null"), nil
	case LabsOff:
		return []byte("false"), nil
	case LabsOn:
		return []byte("true"), nil
	default:
		return nil, fmt.Errorf("invalid Labs preference %d", state)
	}
}

func UnmarshalLabsPreference(data []byte, state *uint8) error {
	var enabled *bool
	if err := json.Unmarshal(data, &enabled); err != nil {
		return err
	}
	switch {
	case enabled == nil:
		*state = LabsUnset
	case *enabled:
		*state = LabsOn
	default:
		*state = LabsOff
	}
	return nil
}
