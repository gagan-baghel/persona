// Package fallback implements validation, cycle-safe expansion, and single-request degradation
// for composite fallback model providers (kind: "fallback").
//
//persona:layer library
package fallback

import (
	"cmp"
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/aiwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// MaxTargets bounds how many ordered targets a single fallback provider may declare.
	MaxTargets = 8
	// MaxDepth bounds how deeply nested fallback providers may reference other fallback providers.
	MaxDepth = 4
)

// ErrValidation marks user-input validation errors for kind: "fallback" providers (HTTP 400).
var ErrValidation = errors.New("invalid fallback provider configuration")

// ErrSkipTarget marks a pre-call target skip (e.g. held, cooling down, circuit open, offline) that
// allows the sequential chain runner to advance to the next target while retaining the underlying error.
var ErrSkipTarget = errors.New("fallback target skipped")

type validationErr struct{ err error }

func (e validationErr) Error() string        { return e.err.Error() }
func (e validationErr) Unwrap() error        { return e.err }
func (e validationErr) Is(target error) bool { return target == ErrValidation }

func invalid(err error) error {
	if err == nil {
		return nil
	}
	return validationErr{err: err}
}

// WrapSkip wraps cause with ErrSkipTarget so RunChain moves on to later candidates while preserving cause
// if every candidate is skipped.
func WrapSkip(cause error) error {
	if cause == nil {
		return ErrSkipTarget
	}
	return skipErr{err: cause}
}

type skipErr struct{ err error }

func (e skipErr) Error() string        { return e.err.Error() }
func (e skipErr) Unwrap() error        { return e.err }
func (e skipErr) Is(target error) bool { return target == ErrSkipTarget }

// ErrKindChange refuses converting an existing provider to or from kind: "fallback".
var ErrKindChange = invalid(i18n.Err("assistant-models_launchers.err_fallback_kind_change"))

// ErrUnsupportedFields refuses non-fallback settings (base_url, api_key, headers, etc.) on a fallback provider.
var ErrUnsupportedFields = invalid(i18n.Err("assistant-models_launchers.err_fallback_fields"))

// InvalidTarget returns a validation error (ErrValidation) for an unknown or malformed target provider.
func InvalidTarget() error {
	return invalid(i18n.Err("assistant-models_launchers.err_fallback_target_provider"))
}

// InvalidEdit wraps a purpose-compatibility refusal as ErrValidation (HTTP 400).
func InvalidEdit(cause error) error {
	return invalid(cause)
}

// IsKnownLegacyProvider reports whether id is one of the built-in legacy.* API connection IDs.
func IsKnownLegacyProvider(id string) bool {
	switch strings.TrimSpace(id) {
	case "legacy.ai", "legacy.triage", "legacy.judge", "legacy.kb":
		return true
	}
	return false
}

var validEfforts = []string{"off", "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"}

// NormalizeProvider canonicalizes a target provider reference ("primary" -> "launcher.primary";
// existing "launcher.*" and "legacy.*" prefixes are preserved).
func NormalizeProvider(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "launcher.") || strings.HasPrefix(p, "legacy.") {
		return p
	}
	return "launcher." + p
}

// NormalizeTargets trims fields and canonicalizes provider identifiers without mutating the input slice.
func NormalizeTargets(targets []proto.FallbackTarget) []proto.FallbackTarget {
	if len(targets) == 0 {
		return nil
	}
	out := make([]proto.FallbackTarget, len(targets))
	for i, t := range targets {
		out[i] = proto.FallbackTarget{
			Provider: NormalizeProvider(t.Provider),
			Model:    strings.TrimSpace(t.Model),
			Effort:   strings.ToLower(strings.TrimSpace(t.Effort)),
		}
	}
	return out
}

// ValidateTargets checks one fallback provider's ordered target list.
func ValidateTargets(selfName string, targets []proto.FallbackTarget) error {
	selfName = strings.TrimSpace(selfName)
	norm := NormalizeTargets(targets)
	if len(norm) == 0 {
		return invalid(i18n.Err("assistant-models_launchers.err_fallback_targets_required"))
	}
	if len(norm) > MaxTargets {
		return invalid(i18n.Err("assistant-models_launchers.err_fallback_targets_limit", i18n.Args{"max": MaxTargets}))
	}
	selfProvider := "launcher." + strings.TrimSpace(selfName)
	type key struct{ provider, model, effort string }
	seen := make(map[key]bool, len(norm))
	for _, t := range norm {
		if t.Provider == "" || t.Provider == "launcher." || t.Provider == "legacy." {
			return invalid(i18n.Err("assistant-models_launchers.err_fallback_target_provider"))
		}
		if strings.HasPrefix(t.Provider, "legacy.") && !IsKnownLegacyProvider(t.Provider) {
			return invalid(i18n.Err("assistant-models_launchers.err_fallback_target_provider"))
		}
		if strings.IndexFunc(t.Provider, unicode.IsControl) >= 0 || len(t.Provider) > 200 {
			return invalid(i18n.Err("assistant-models_launchers.err_fallback_target_provider"))
		}
		if name, ok := strings.CutPrefix(t.Provider, "launcher."); ok && proto.IsExternalLauncher(name) {
			return invalid(i18n.Err("external-adapter.purpose_unsupported"))
		}
		if selfName != "" && t.Provider == selfProvider {
			return invalid(i18n.Err("assistant-models_launchers.err_fallback_self", i18n.Args{"name": selfName}))
		}
		if len(t.Model) > 200 || strings.IndexFunc(t.Model, unicode.IsControl) >= 0 {
			return invalid(i18n.Err("assistant-models_launchers.err_fallback_model_invalid"))
		}
		if t.Effort != "" && !slices.Contains(validEfforts, t.Effort) {
			return invalid(i18n.Err("assistant-models_launchers.err_fallback_effort", i18n.Args{"effort": strconv.Quote(t.Effort)}))
		}
		k := key{t.Provider, t.Model, t.Effort}
		if seen[k] {
			label := t.Provider
			if t.Model != "" {
				label += "/" + t.Model
			}
			return invalid(i18n.Err("assistant-models_launchers.err_fallback_duplicate", i18n.Args{"target": label}))
		}
		seen[k] = true
	}
	return nil
}

// ValidateGraph ensures all kind: "fallback" providers form an acyclic graph bounded by MaxDepth.
func ValidateGraph(providers []proto.ManagedLauncher) error {
	byName := make(map[string]proto.ManagedLauncher)
	for _, p := range providers {
		if p.Kind == proto.KindFallback {
			byName[p.Name] = p
		}
	}
	var walk func(name string, stack map[string]bool, depth int) error
	walk = func(name string, stack map[string]bool, depth int) error {
		if stack[name] {
			return invalid(i18n.Err("assistant-models_launchers.err_fallback_cycle", i18n.Args{"name": name}))
		}
		if depth > MaxDepth {
			return invalid(i18n.Err("assistant-models_launchers.err_fallback_depth", i18n.Args{"max": MaxDepth}))
		}
		p, ok := byName[name]
		if !ok {
			return nil
		}
		stack[name] = true
		defer delete(stack, name)
		for _, t := range NormalizeTargets(p.Fallbacks) {
			if targetName, ok := strings.CutPrefix(t.Provider, "launcher."); ok {
				if _, nested := byName[targetName]; nested {
					if err := walk(targetName, stack, depth+1); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	for name := range byName {
		if err := walk(name, map[string]bool{}, 1); err != nil {
			return err
		}
	}
	return nil
}

// Expand flattens fallback provider name into ordered concrete targets, guarding against cycles and MaxDepth.
// Caller model/effort overrides apply only when a target does not pin its own value.
func Expand(providers []proto.ManagedLauncher, name, overrideModel, overrideEffort string) []proto.FallbackTarget {
	byName := make(map[string]proto.ManagedLauncher)
	for _, p := range providers {
		if p.Kind == proto.KindFallback {
			byName[p.Name] = p
		}
	}
	type key struct{ provider, model, effort string }
	seenLeaf := map[key]bool{}
	var out []proto.FallbackTarget
	var walk func(curName, inheritedModel, inheritedEffort string, visiting map[string]bool, depth int)
	walk = func(curName, inheritedModel, inheritedEffort string, visiting map[string]bool, depth int) {
		if depth > MaxDepth || visiting[curName] {
			return
		}
		p, ok := byName[curName]
		if !ok {
			return
		}
		visiting[curName] = true
		defer delete(visiting, curName)
		for _, t := range NormalizeTargets(p.Fallbacks) {
			model := cmp.Or(t.Model, inheritedModel)
			effort := cmp.Or(t.Effort, inheritedEffort)
			if targetName, ok := strings.CutPrefix(t.Provider, "launcher."); ok {
				if _, nested := byName[targetName]; nested {
					walk(targetName, model, effort, visiting, depth+1)
					continue
				}
			}
			k := key{t.Provider, model, effort}
			if seenLeaf[k] {
				continue
			}
			seenLeaf[k] = true
			out = append(out, proto.FallbackTarget{Provider: t.Provider, Model: model, Effort: effort})
		}
	}
	walk(strings.TrimSpace(name), strings.TrimSpace(overrideModel), strings.ToLower(strings.TrimSpace(overrideEffort)), map[string]bool{}, 1)
	return out
}

// DirectReferences returns display names of fallback providers that directly target providerID.
func DirectReferences(providers []proto.ManagedLauncher, providerID string) []string {
	target := NormalizeProvider(providerID)
	if target == "" {
		return nil
	}
	var uses []string
	for _, p := range providers {
		if p.Kind != proto.KindFallback {
			continue
		}
		for _, t := range NormalizeTargets(p.Fallbacks) {
			if t.Provider == target {
				uses = append(uses, cmp.Or(p.Name, target))
				break
			}
		}
	}
	return uses
}

// ExpandLauncherNames expands launcher names (including fallback providers) into unique concrete launcher names.
func ExpandLauncherNames(providers []proto.ManagedLauncher, names []string) []string {
	byName := make(map[string]bool)
	for _, p := range providers {
		if p.Kind == proto.KindFallback {
			byName[p.Name] = true
		}
	}
	var out []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	for _, raw := range names {
		name := strings.TrimPrefix(strings.TrimSpace(raw), "launcher.")
		if name == "" {
			continue
		}
		if byName[name] {
			for _, leaf := range Expand(providers, name, "", "") {
				if ln, ok := strings.CutPrefix(leaf.Provider, "launcher."); ok {
					add(ln)
				}
			}
			continue
		}
		add(name)
	}
	return out
}

// ShouldDegrade reports whether a direct-API call failure should advance to the next target in a fallback chain.
// Caller cancellation, already-streamed partial text, model refusals, context overflows, and deterministic client
// bad-request payloads (non-model/image 400/422) never degrade.
func ShouldDegrade(ctx context.Context, err error, streamedText bool) bool {
	if err == nil || streamedText {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	if errors.Is(err, ErrSkipTarget) {
		return true
	}
	if errors.Is(err, ai.ErrRefused) || ai.IsContextTooLong(err) || ai.IsNotConfigured(err) {
		return false
	}
	if ai.IsPaused(err) || ai.IsModelUnavailable(err) || ai.IsModelUnavailableErr(err) || ai.IsImageInputUnsupported(err) {
		return true
	}
	switch ai.HTTPStatus(err) {
	case 401, 402, 403, 408, 429, 500, 502, 503, 504, 529:
		return true
	case 400, 422:
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

// RunChain attempts targets sequentially within one request, degrading on ShouldDegrade errors while guarding
// against retrying after partial text was streamed to req.OnText.
func RunChain(
	ctx context.Context,
	req ai.Request,
	targets []proto.FallbackTarget,
	attempt func(ctx context.Context, index int, target proto.FallbackTarget, req ai.Request) (ai.Reply, error),
	onDegrade func(from, to proto.FallbackTarget, err error),
) (ai.Reply, error) {
	var firstSkipErr error
	var lastErr error
	attemptedAny := false
	for i, target := range targets {
		if ctx != nil && ctx.Err() != nil {
			if lastErr != nil {
				return ai.Reply{}, lastErr
			}
			return ai.Reply{}, ctx.Err()
		}
		streamed := false
		callReq := req
		if req.OnText != nil {
			orig := req.OnText
			callReq.OnText = func(chunk string) {
				if chunk != "" {
					streamed = true
				}
				orig(chunk)
			}
		}
		reply, err := attempt(ctx, i, target, callReq)
		if err == nil {
			return reply, nil
		}
		if errors.Is(err, ErrSkipTarget) {
			if firstSkipErr == nil {
				if u := errors.Unwrap(err); u != nil {
					firstSkipErr = u
				} else {
					firstSkipErr = err
				}
			}
			continue
		}
		attemptedAny = true
		lastErr = err
		if i+1 < len(targets) && ShouldDegrade(ctx, err, streamed) {
			if onDegrade != nil {
				onDegrade(target, targets[i+1], err)
			}
			continue
		}
		return reply, err
	}
	if attemptedAny && lastErr != nil {
		return ai.Reply{}, lastErr
	}
	if firstSkipErr != nil {
		return ai.Reply{}, firstSkipErr
	}
	return ai.Reply{}, aiwire.ErrNotConfigured
}
