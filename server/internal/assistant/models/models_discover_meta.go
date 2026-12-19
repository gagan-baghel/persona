package models

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models/probeutil"
	"github.com/nwverse/persona/server/internal/proto"
)

// What a gateway says of a model beyond its id, name and window (#8778, docs/integrations/launchers.md "Connection
// tests and model discovery"): its thinking levels, or that it takes none; its output limit; whether it takes images
// and tools; and whether it is a chat model at all. Everything is read by the shape of the fields, never by which
// gateway answered, in the spellings the common model lists use (cindy's parseModelsListResponse reads the same).

// CapabilitiesTimeout bounds GET /v1/model-capabilities, which only adds to a list already read (a var for the tests).
var CapabilitiesTimeout = 5 * time.Second

func readModelMeta(fields map[string]json.RawMessage, m *proto.ProviderModel) (chat, guessed bool) {
	return probeutil.ReadModelMeta(fields, m)
}

func knownEfforts(words []string) []string { return probeutil.KnownEfforts(words) }

// guessNoEffort settles a model whose parameter list suggested it takes no level (readModelMeta's guessed), once its
// repeated entries and the capability report are read: it takes none only if none of them said anything of its levels
// and the built-in catalog knows no levels for it (exact or inherited). A wrong "none" costs more than "unknown": the
// launch paths then send no thinking level at all.
func guessNoEffort(m proto.ProviderModel) proto.ProviderModel {
	if reportedLevels(m) {
		return m
	}
	if c, ok := CatalogModel(m.ID); ok && len(c.Efforts) > 0 {
		return m
	}
	m.NoEffort = true
	return m
}

// reportedLevels: m says something of its thinking levels, either levels or none.
func reportedLevels(m proto.ProviderModel) bool { return len(m.AllEfforts) > 0 || m.NoEffort }

// settleDiscoveredEfforts turns the gateway's words read into m (readModelMeta) into what discovery answers: Efforts
// as Claude Code takes them (proto.ProjectEfforts), AllEfforts only when the gateway named a level outside those, the
// default as Claude Code takes it and only when it is one of Efforts; a model that takes none keeps no level at all.
func settleDiscoveredEfforts(m proto.ProviderModel) proto.ProviderModel {
	levels := m.AllEfforts
	m.AllEfforts, m.Efforts = nil, nil
	if m.NoEffort {
		m.DefaultEffort = ""
		return m
	}
	if len(levels) > 0 {
		m.Efforts = proto.ProjectEfforts(levels, proto.EffortLevels)
		if slices.ContainsFunc(levels, func(e string) bool { return !slices.Contains(proto.EffortLevels, e) }) {
			m.AllEfforts = levels
		}
	}
	m.DefaultEffort = projectedDefault(m.DefaultEffort, m.Efforts)
	return m
}

// projectedDefault is def as Claude Code takes it, "" unless it is one of efforts (any, while those are unknown).
func projectedDefault(def string, efforts []string) string {
	p := proto.ProjectEfforts([]string{def}, proto.EffortLevels)
	if len(p) == 0 || len(efforts) > 0 && !slices.Contains(efforts, p[0]) {
		return ""
	}
	return p[0]
}

// ProviderEffortVocab is the thinking levels a provider's agent or API takes: a direct API connection none and
// Claude Code's (purposes send "off" / "none" as no thinking; ai.ApplyReasoningEffort), a Codex launcher Codex's
// (proto.CodexEffortLevels), every other launcher Claude Code's (proto.EffortLevels).
func ProviderEffortVocab(kind, agent string) []string {
	switch {
	case kind == "api":
		return append([]string{"none"}, proto.EffortLevels...)
	case agent == "codex":
		return proto.CodexEffortLevels
	}
	return proto.EffortLevels
}

// SettleSavedEfforts keeps m's levels in the words vocab takes (providerEffortVocab) as a provider is saved:
// AllEfforts only while it adds a level to Efforts and still agrees with them (levels changed by hand leave Efforts the
// truth); NoEffort only while no level is chosen, a default level included (a level chosen undoes the none).
func SettleSavedEfforts(m proto.ProviderModel, vocab []string) proto.ProviderModel {
	if len(m.Efforts) > 0 || m.DefaultEffort != "" {
		m.NoEffort = false
	}
	if m.NoEffort {
		m.AllEfforts, m.DefaultEffort = nil, ""
		return m
	}
	all := proto.ProjectEfforts(knownEfforts(m.AllEfforts), vocab)
	if !slices.ContainsFunc(all, func(e string) bool { return !slices.Contains(proto.EffortLevels, e) }) ||
		!slices.Equal(proto.ProjectEfforts(all, proto.EffortLevels), proto.ProjectEfforts(m.Efforts, proto.EffortLevels)) {
		all = nil
	}
	m.AllEfforts = all
	return m
}

// reportedKeys are the ProviderModel fields only a gateway's report fills in.
var reportedKeys = []string{"max_output_tokens", "all_efforts", "no_effort", "image_input", "tool_calls"}

// keepReported is m as a client sends it, with what the gateway reported of it kept from the stored models when the
// client named none of reportedKeys for it (named: launcherInput.modelsNamed): an app from before these fields (the
// iOS and Android editors) resends a model without them, while the web names them for every model, so what it leaves
// out is cleared. settleSavedEfforts then drops what no longer agrees with the levels sent.
func keepReported(m proto.ProviderModel, stored []proto.ProviderModel, named bool) proto.ProviderModel {
	if named || reportedLevels(m) || m.MaxOutputTokens != 0 || m.ImageInput != nil || m.ToolCalls != nil {
		return m
	}
	if i := slices.IndexFunc(stored, func(o proto.ProviderModel) bool { return o.ID == m.ID }); i >= 0 {
		o := stored[i]
		m.MaxOutputTokens, m.AllEfforts, m.NoEffort, m.ImageInput, m.ToolCalls = o.MaxOutputTokens, o.AllEfforts, o.NoEffort, o.ImageInput, o.ToolCalls
	}
	return m
}

// mergeModelMeta fills what first leaves unsaid from next (a repeated entry, the capability report). Levels taken from
// next bring next's default unless first's is one of them.
func mergeModelMeta(first, next proto.ProviderModel) proto.ProviderModel {
	if !reportedLevels(first) && reportedLevels(next) {
		first.AllEfforts, first.NoEffort = next.AllEfforts, next.NoEffort
		if next.DefaultEffort != "" && !slices.Contains(next.AllEfforts, first.DefaultEffort) {
			first.DefaultEffort = next.DefaultEffort
		}
	}
	if first.DefaultEffort == "" && !first.NoEffort {
		first.DefaultEffort = next.DefaultEffort
	}
	if first.MaxOutputTokens == 0 {
		first.MaxOutputTokens = next.MaxOutputTokens
	}
	if first.ImageInput == nil {
		first.ImageInput = next.ImageInput
	}
	if first.ToolCalls == nil {
		first.ToolCalls = next.ToolCalls
	}
	return first
}

// CapabilityProtocol is the protocol a gateway's capability report is asked about: the one the provider's
// requests go on (a Codex launcher's Responses whatever its stored api).
func (t probeTarget) CapabilityProtocol() string {
	switch {
	case t.Agent == "codex" || t.Api == "responses":
		return "responses"
	case t.Api == "chat":
		return "chat_completions"
	}
	return "messages"
}

// applyCapabilities adds a gateway's capability report (GET <base>/v1/model-capabilities?protocol=…, {"data":
// [{"model_id","protocols":[…],"reasoning":{"status","allowed","default"}}]}) to models read from its list: it fills
// what the list left unsaid, and a model it lists with no protocol (none it can be reached on with the provider's
// protocol) is left out. The report only adds: a gateway without one (404), any failure, an answer it can't read or
// one past capabilitiesTimeout leaves the list as it was. Not asked when the list is empty, or read from an endpoint
// other than the base's (DeepSeek's documented /models), where there is no such report.
func (t *probeTarget) applyCapabilities(ctx context.Context, models []proto.ProviderModel, guessed map[string]bool) []proto.ProviderModel {
	if len(models) == 0 || t.modelsEndpoint() != t.endpoint("models") {
		return models
	}
	ctx, cancel := context.WithTimeout(ctx, CapabilitiesTimeout)
	defer cancel()
	res, err := t.send(ctx, http.MethodGet, t.endpoint("model-capabilities")+"?"+url.Values{"protocol": {t.CapabilityProtocol()}}.Encode(), nil)
	if err != nil {
		return models
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return models
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return models
	}
	var report struct {
		Data []map[string]json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &report) != nil {
		return models
	}
	byID := map[string]proto.ProviderModel{}
	unreachable := map[string]bool{}
	for _, fields := range report.Data {
		id := strings.TrimSpace(cmp.Or(rawString(fields["model_id"]), rawString(fields["id"])))
		if id == "" {
			continue
		}
		if _, dup := byID[id]; dup || unreachable[id] {
			continue // the first entry for an id is its answer
		}
		var m proto.ProviderModel
		// protocols: [] is the report saying so; a list it can't read says nothing (rawStrings)
		if protocols, ok := rawStrings(fields["protocols"]); ok && len(protocols) == 0 {
			unreachable[id] = true
			continue
		}
		chat, guess := readModelMeta(fields, &m)
		if !chat {
			unreachable[id] = true
			continue
		}
		if guess {
			guessed[id] = true
		}
		byID[id] = m
	}
	out := models[:0:0]
	for _, m := range models {
		if unreachable[m.ID] {
			continue
		}
		if c, ok := byID[m.ID]; ok {
			m = mergeModelMeta(m, c)
		}
		out = append(out, m)
	}
	return out
}

func rawString(raw json.RawMessage) string            { return probeutil.RawString(raw) }
func rawStrings(raw json.RawMessage) ([]string, bool) { return probeutil.RawStrings(raw) }
func firstTokens(raws ...json.RawMessage) int         { return probeutil.FirstTokens(raws...) }

func BoolPtr(b bool) *bool { return &b }

// staleFalseImageInputIDs returns the sorted IDs of stored models whose cached image_input is
// explicitly false while fresh gateway discovery reports image_input true.
func staleFalseImageInputIDs(stored, discovered []proto.ProviderModel) []string {
	if len(stored) == 0 || len(discovered) == 0 {
		return nil
	}
	supportsImage := make(map[string]bool, len(discovered))
	for _, m := range discovered {
		if m.ImageInput != nil && *m.ImageInput {
			supportsImage[m.ID] = true
		}
	}
	if len(supportsImage) == 0 {
		return nil
	}
	var ids []string
	for _, m := range stored {
		if m.ImageInput != nil && !*m.ImageInput && supportsImage[m.ID] && !slices.Contains(ids, m.ID) {
			ids = append(ids, m.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

// promoteStoredImageInput updates cached image_input=false flags to true on a stored provider
// when fresh gateway discovery confirms image support, leaving credentials and other models untouched.
func (c *Component) promoteStoredImageInput(ctx context.Context, name, expectedBase string, modelIDs []string) []string {
	if c.host.Store() == nil || strings.TrimSpace(name) == "" || len(modelIDs) == 0 {
		return nil
	}
	c.models.Mu.Lock()
	defer c.models.Mu.Unlock()
	list, err := c.ReadStoredLaunchers(ctx)
	if err != nil {
		return nil
	}
	idx := slices.IndexFunc(list, func(l StoredLauncher) bool {
		return l.Name == name && l.ChannelAlias == ""
	})
	if idx < 0 || strings.TrimSpace(list[idx].BaseURL) != strings.TrimSpace(expectedBase) {
		return nil
	}
	models := slices.Clone(list[idx].Models)
	var updated []string
	for i, m := range models {
		if m.ImageInput != nil && !*m.ImageInput && slices.Contains(modelIDs, m.ID) {
			models[i].ImageInput = BoolPtr(true)
			updated = append(updated, m.ID)
		}
	}
	if len(updated) == 0 {
		return nil
	}
	list[idx].Models = models
	if err := c.storeManagedLaunchers(ctx, list); err != nil {
		c.host.Logf("launchers: failed to persist refreshed image_input metadata for %s: %v", name, err)
		return nil
	}
	c.host.Logf("launchers: refreshed image_input=true for %s (%s)", name, strings.Join(updated, ", "))
	return updated
}

// refreshStoredImageInputMetadata re-discovers stored providers that still carry cached image_input=false
// models (e.g. discovered before MIME-typed modalities like "image/jpeg" were recognized) and repairs any
// false negatives without touching credentials or genuinely text-only models.
func (c *Component) refreshStoredImageInputMetadata(ctx context.Context) {
	if c.host.Store() == nil {
		return
	}
	list, ok := c.StoredLaunchersKnown(ctx)
	if !ok {
		return
	}
	var names []string
	for _, l := range list {
		if l.ChannelAlias != "" || strings.TrimSpace(l.BaseURL) == "" {
			continue
		}
		if slices.ContainsFunc(l.Models, func(m proto.ProviderModel) bool {
			return m.ImageInput != nil && !*m.ImageInput
		}) {
			names = append(names, l.Name)
		}
	}
	for _, name := range names {
		if ctx.Err() != nil {
			return
		}
		out := c.ProviderDiscover(ctx, ProbeInput{Name: name})
		if errMsg, _ := out["error"].(string); errMsg != "" {
			c.host.Logf("launchers: startup image_input refresh skipped for %s: %s", name, errMsg)
		}
	}
}
