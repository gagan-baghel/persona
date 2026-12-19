package tooltelemetry

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/promptcontent"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Inventory resolves the execution environment using manager-owned state.
type Inventory struct {
	device          func(context.Context, string) (assistantwire.Device, bool)
	session         func(context.Context, string, string) (proto.Session, bool)
	cwd             func(assistantwire.Device) string
	isGuest         func(context.Context, string, string) bool
	call            func(context.Context, string, string, any, any) error
	profile         func(context.Context) assistantwire.Profile
	model           func(context.Context, string, string, map[string]any, i18n.Lang) error
	requestLanguage func(context.Context) i18n.Lang
	pins            func(context.Context, bool) assistantwire.PinnedSkillSelection
	writeBoundary   func() proto.AssistantWriteBoundary
	// owner is read on every call: routes are registered once, and the manager's id is its state, not a copy.
	owner func() string
}

func NewInventory(device func(context.Context, string) (assistantwire.Device, bool),
	session func(context.Context, string, string) (proto.Session, bool), cwd func(assistantwire.Device) string,
	isGuest func(context.Context, string, string) bool, call func(context.Context, string, string, any, any) error,
	profile func(context.Context) assistantwire.Profile, model func(context.Context, string, string, map[string]any, i18n.Lang) error,
	requestLanguage func(context.Context) i18n.Lang,
	pins func(context.Context, bool) assistantwire.PinnedSkillSelection, owner func() string, writeBoundary func() proto.AssistantWriteBoundary) Inventory {
	return Inventory{device: device, session: session, cwd: cwd, isGuest: isGuest, call: call, profile: profile, model: model,
		requestLanguage: requestLanguage, pins: pins, owner: owner, writeBoundary: writeBoundary}
}

// SkillCatalog uses only manager-owned conversation/directory facts. The old GET /skills inventory
// remains unchanged for old clients; catalog mode must be explicitly acknowledged by the node.
func (s Inventory) SkillCatalog(ctx context.Context, machine, sid string, params map[string]any) (assistantskills.Catalog, error) {
	d, known := s.device(ctx, machine)
	if !known {
		return assistantskills.Catalog{}, errors.New("assistant execution environment is unavailable")
	}
	cwd := s.cwd(d)
	if params["task_execution"] == true {
		cwd, _ = params["cwd"].(string)
	}
	if sid != "" {
		c, ok := s.session(ctx, machine, sid)
		cfg := s.profile(ctx)
		main := cfg.Main == sid && cfg.MainMachineID == machine
		if !main && (!ok || !c.Assistant) {
			return assistantskills.Catalog{}, &rpc.Error{Code: "not_found", Message: "assistant conversation is unavailable"}
		}
		if ok && c.Cwd != "" {
			cwd = c.Cwd
		}
		if s.isGuest(ctx, machine, sid) {
			return assistantskills.Catalog{}, errors.New("skill selection is unavailable for this conversation")
		}
	}
	request := map[string]any{"catalog": true, "cwd": cwd, "session_id": sid, "machine_id": machine, "skill_owner": s.owner()}
	for _, key := range []string{"launcher", "config_dir"} {
		if value, ok := params[key]; ok {
			request[key] = value
		}
	}
	var catalog assistantskills.Catalog
	if err := s.call(ctx, machine, "skills.list", request, &catalog); err != nil {
		return catalog, err
	}
	if catalog.Version != 1 {
		return catalog, errors.New("this computer does not support skill selection; update Persona on it")
	}
	return catalog, nil
}

func (s Inventory) InventoryRoutes(handle func(string, http.HandlerFunc)) {
	CLIInventoryRoute(handle, s.localCLICapabilities)
	// Full credentials only (no extension scope): this is the person's explicit per-message picker.
	handle("GET /api/v1/assistant/skills", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		machine, sid := r.URL.Query().Get("machine_id"), r.URL.Query().Get("session_id")
		if machine == "" {
			machine = s.profile(ctx).MachineID
		}
		if sid != "" {
			if c, ok := s.session(ctx, machine, sid); !ok || !c.Assistant {
				cfg := s.profile(ctx)
				if cfg.Main != sid || cfg.MainMachineID != machine {
					apierr.Write(w, http.StatusNotFound, errors.New("assistant conversation is unavailable"))
					return
				}
			}
		}
		params, err := s.skillDiscoveryParams(ctx, machine, sid, r.URL.Query().Get("launcher"))
		if err != nil {
			apierr.Call(w, err)
			return
		}
		catalog, err := s.SkillCatalog(ctx, machine, sid, params)
		if err != nil {
			apierr.Call(w, err)
			return
		}
		apierr.WriteJSON(w, catalog)
	})
}

func (s Inventory) skillDiscoveryParams(ctx context.Context, machine, sid, launcher string) (map[string]any, error) {
	params := map[string]any{}
	if launcher != "" {
		params["launcher"] = launcher
	}
	err := s.model(ctx, machine, sid, params, s.requestLanguage(ctx))
	return params, err
}

func (s Inventory) localCLICapabilities(ctx context.Context, machine, sid, launcher string) assistantwire.CLICapabilities {
	settings := s.profile(ctx)
	machine = cmp.Or(machine, settings.MachineID)
	launcher = cmp.Or(launcher, settings.Launcher, "claude")
	d, ok := s.device(ctx, machine)
	if !ok || !d.Online {
		return unavailableCLIInventory(launcher, assistantwire.CLICapabilitiesOffline)
	}
	cwd := s.cwd(d)
	space := false
	if sid != "" {
		row, ok := s.session(ctx, machine, sid)
		if !ok || s.isGuest(ctx, machine, sid) {
			return unavailableCLIInventory(launcher, assistantwire.CLICapabilitiesUnavailable)
		}
		cwd = cmp.Or(row.Cwd, cwd)
		space = row.Assistant && row.Space != "" && row.Space != "health"
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var out assistantwire.CLICapabilities
	in := assistantwire.CLICapabilitiesRequest{Launcher: launcher, Cwd: cwd, Language: i18n.From(ctx).Name(),
		PinnedSkills: s.pins(ctx, space)}
	if err := s.call(ctx, machine, assistantwire.DeviceCLICapabilities, in, &out); err == nil && out.Status != "" {
		out.WriteBoundary = nil
		if sid == "" || (settings.Main == sid && settings.MainMachineID == machine && !space) {
			out.WriteBoundary = s.cliWriteBoundary(out.Engine)
		}
		return out
	} else if errors.Is(err, apierr.ErrOffline) {
		return unavailableCLIInventory(launcher, assistantwire.CLICapabilitiesOffline)
	}
	return unavailableCLIInventory(launcher, assistantwire.CLICapabilitiesUnavailable)
}

func (s Inventory) cliWriteBoundary(engine assistantwire.CLIEngine) *assistantwire.CLIWriteBoundary {
	if s.writeBoundary == nil {
		return nil
	}
	switch engine {
	case assistantwire.CLIClaude, assistantwire.CLICodex, assistantwire.CLIAgy:
		policy := s.writeBoundary()
		if policy.IsZero() {
			return &assistantwire.CLIWriteBoundary{Mode: proto.AssistantWriteOff}
		}
		return &assistantwire.CLIWriteBoundary{Mode: policy.Mode, OSSandbox: policy.OSSandbox}
	default:
		return nil
	}
}

// ValidateSkillSelections runs only for explicit selections. Ordinary messages never depend on inventory availability.
func (s Inventory) ValidateSkillSelections(ctx context.Context, machine, sid string, params map[string]any) error {
	delete(params, "skill_owner")
	text, _ := params["text"].(string)
	refs, err := assistantskills.References(text)
	if err != nil {
		return skillReferenceError()
	}
	if len(refs) == 0 {
		return nil
	}
	catalog, err := s.SkillCatalog(ctx, machine, sid, params)
	if err != nil {
		return skillReferenceError()
	}
	if _, err := assistantskills.Resolve(text, catalog.Skills); err != nil {
		return skillReferenceError()
	}
	params["skill_owner"] = s.owner()
	return nil
}

// A scheduled selection requires a node that understands the complete scheduled prompt contract.
func (s Inventory) ValidateTaskSelections(ctx context.Context, machine, sid string, params map[string]any, promptSelections bool) error {
	if err := s.ValidateSkillSelections(ctx, machine, sid, params); err != nil {
		return err
	}
	if !promptSelections {
		return nil
	}
	text, _ := params["text"].(string)
	files, err := promptcontent.Files(text)
	if err != nil {
		return &rpc.Error{Code: "file_unavailable", Message: i18n.T(i18n.From(ctx), "assistant-schedule.selected_file_unavailable"), Data: []byte(`{"delivered":"none","retryable":false}`)}
	}
	if len(files) > 0 || params["skill_owner"] != nil {
		params["task_input"] = true
	}
	if len(files) > 0 {
		params["prompt_language"] = s.requestLanguage(ctx).Name()
	}
	return nil
}

func skillReferenceError() error {
	return &rpc.Error{Code: "skill_unavailable", Message: assistantskills.ErrReference.Error(),
		Data: []byte(`{"delivered":"none","retryable":false}`)}
}
