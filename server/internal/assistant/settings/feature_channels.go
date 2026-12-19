package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/featurechannel"
	"github.com/nwverse/persona/server/internal/assistant/featurechannel/featurechanneladapt"
	"github.com/nwverse/persona/server/internal/assistant/memrecall"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// AcceptFeatureEdit checks a profile patch's feature channel and per-feature choices before anything is written, health
// saying whether the manager runs the Health module (featurechanneladapt.Check), and refuses a choice the same patch
// also sets through its own setting (feature_set_twice). It writes the refusal, 409 for a removed feature and 400
// otherwise, and says false.
func AcceptFeatureEdit(w http.ResponseWriter, fields ProfileFields, e assistantwire.FeatureEdit, health bool) bool {
	rejection, refused := assistantwire.FeatureEditRejection{}, false
	var modules []featurechannel.Module
	if health {
		modules = append(modules, featurechannel.ModuleHealth())
	}
	featurechanneladapt.Check(e, modules...).Match(func(r assistantwire.FeatureEditRejection) { rejection, refused = r, true }, func() {})
	for _, id := range slices.Sorted(maps.Keys(e.FeatureOverrides)) {
		if !refused && fields.Has(id) {
			rejection, refused = assistantwire.FeatureEditRejection{Code: "feature_set_twice", Feature: id}, true
		}
	}
	if !refused {
		return true
	}
	status, args := http.StatusBadRequest, i18n.Args{"id": rejection.Feature}
	if rejection.Removed {
		status = http.StatusConflict
	}
	var err error
	switch rejection.Code {
	case "unknown_feature_channel":
		err = i18n.Err("assistant-profile.unknown_feature_channel")
	case "unknown_feature":
		err = i18n.Err("assistant-profile.unknown_feature", args)
	case "feature_removed":
		err = i18n.Err("assistant-profile.feature_removed", args)
	case "feature_set_through_ui_labs":
		err = i18n.Err("assistant-profile.feature_set_through_ui_labs", args)
	case "feature_set_twice":
		err = i18n.Err("assistant-profile.feature_set_twice", args)
	case "feature_module_off":
		err = UnavailableModuleSetting(rejection.Feature)
	default:
		err = i18n.Err("assistant-profile.feature_not_per_manager", args)
	}
	apierr.WriteCode(w, status, rejection.Code, err)
	return false
}

// PatchLabs is PatchUILabs on labs, then the edit's feature channel and per-feature choices on labs and r
// (featurechanneladapt.Edit). A stale expected value in the edit is ErrLabsConflict, and nothing changes.
func PatchLabs(labs *assistantwire.UILabs, r *featurechanneladapt.Record, patch assistantwire.UILabs,
	expected map[string]*bool, resets map[string]bool, e assistantwire.FeatureEdit) error {
	if err := PatchUILabs(labs, patch, expected, resets); err != nil {
		return err
	}
	edited, record, err := featurechanneladapt.Edit(*labs, *r, e)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrLabsConflict, err)
	}
	*labs, *r = edited, record
	return nil
}

// SeeFeatureStages records, once on start, the stage this manager sees for each feature and the previous behaviors it
// keeps (featurechanneladapt.SeeStages), in the assistant settings stored under key. Only feature_seen_stage and
// feature_kept_previous change, and only when they differ; a store without settings is left alone. changed runs after
// a write, and a failure is logged and leaves the settings as they were.
func SeeFeatureStages(ctx context.Context, st SettingsStore, key string, changed func(), logf func(string, ...any)) {
	var stored map[string]json.RawMessage
	found, err := st.Setting(ctx, key, &stored)
	if err != nil || !found {
		if err != nil {
			logf("assistant: settings: recording feature stages: %v", err)
		}
		return
	}
	var typed struct {
		assistantwire.UILabs
		featurechanneladapt.Record
	}
	raw, err := json.Marshal(stored)
	if err == nil {
		err = json.Unmarshal(raw, &typed)
	}
	if err != nil {
		logf("assistant: settings: recording feature stages: %v", err)
		return
	}
	next := featurechanneladapt.SeeStages(typed.UILabs, typed.Record)
	if maps.Equal(next.FeatureSeenStage, typed.FeatureSeenStage) && slices.Equal(next.FeatureKeptPrevious, typed.FeatureKeptPrevious) {
		return
	}
	for name, value := range map[string]any{"feature_seen_stage": next.FeatureSeenStage, "feature_kept_previous": next.FeatureKeptPrevious} {
		if stored[name], err = json.Marshal(value); err != nil {
			logf("assistant: settings: recording feature stages: %v", err)
			return
		}
	}
	if err := st.PutSetting(ctx, key, stored); err != nil {
		logf("assistant: settings: recording feature stages: %v", err)
		return
	}
	changed()
}

// FeatureRecord is r with what manager.json and the settings kept outside r say for the features the feature channel
// decides beside them (#35758): manager.json's assistant.memory_dreaming as its default, where the manager's own file
// names it (h), the saved tool surface as the owner's choice and manager.json's assistant.sota_tool_surface (file) as a
// lock. An invalid mode says nothing.
func FeatureRecord(r featurechanneladapt.Record, h assistantwire.Placement, saved, file assistantwire.ToolSurfaceMode) featurechanneladapt.Record {
	if h.MemoryDreamingSet || h.MemoryDreaming {
		r = r.WithFileDefault(featurechannel.FeatureMemoryDreaming(), h.MemoryDreaming)
	}
	if saved.Valid() {
		r = r.WithChoiceElsewhere(featurechannel.FeatureSotaToolSurface(), saved == assistantwire.ToolSurfaceCompact)
	}
	if file.Valid() {
		r = r.WithLock(featurechannel.FeatureSotaToolSurface(), file == assistantwire.ToolSurfaceCompact)
	}
	return r
}

// MemoryDreamingOn says whether memory dreaming is on for settings labs and r: the owner's saved choice, else
// manager.json's default (h), else a kept previous behavior, else the feature channel (#35758).
func MemoryDreamingOn(labs assistantwire.UILabs, r featurechanneladapt.Record, h assistantwire.Placement) bool {
	return featurechanneladapt.FromSettings(r.Channel(), labs, FeatureRecord(r, h, "", "")).On(featurechannel.FeatureMemoryDreaming())
}

// ToolSurfaceChannelOn says whether a kept previous behavior or the feature channel turns sota_tool_surface on for
// settings labs and r: the default ResolveToolSurface uses while nothing is saved and manager.json sets nothing.
func ToolSurfaceChannelOn(labs assistantwire.UILabs, r featurechanneladapt.Record) bool {
	return featurechanneladapt.FromSettings(r.Channel(), labs, r).On(featurechannel.FeatureSotaToolSurface())
}

// ServerLocks is r with the features manager.json or the environment still decide alone locked to what they say
// (#35758): attention_decay to decayOn (manager.json's assistant.attention_decay) and memrecall_snr to
// PERSONA_MEMRECALL_SNR. Unset is a lock off, as these features read it, so the channel never turns them on.
func ServerLocks(r featurechanneladapt.Record, decayOn bool) featurechanneladapt.Record {
	return r.WithLock(featurechannel.FeatureAttentionDecay(), decayOn).
		WithLock(featurechannel.FeatureMemrecallSNR(), memrecall.RecallSNREnabled(os.Getenv))
}

// RecallSNROn says whether tiered memory recall scoring is on: the registry's decision, locked to
// PERSONA_MEMRECALL_SNR (ServerLocks).
func RecallSNROn() bool {
	r := ServerLocks(featurechanneladapt.Record{}, false)
	return featurechanneladapt.FromSettings(featurechannel.ChannelStable(), assistantwire.UILabs{}, r).On(featurechannel.FeatureMemrecallSNR())
}
