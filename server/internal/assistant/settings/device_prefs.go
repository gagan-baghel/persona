package settings

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

type devicePrefInput struct {
	Scope  string                        `json:"scope"`
	Key    devicewire.DevicePrefKey      `json:"key"`
	Target devicewire.DevicePrefTargetID `json:"target"`
	Value  json.RawMessage               `json:"value"`
}

type devicePrefOption struct {
	Key     devicewire.DevicePrefKey     `json:"key"`
	Values  []devicewire.DevicePrefValue `json:"values,omitempty"`
	Gesture bool                         `json:"user_gesture_required,omitempty"`
}

var devicePrefOptions = []devicePrefOption{
	{Key: devicewire.DevicePrefKeyDeviceTheme, Values: []devicewire.DevicePrefValue{
		devicewire.DevicePrefValueSystem, devicewire.DevicePrefValueLight, devicewire.DevicePrefValueDark}},
	{Key: devicewire.DevicePrefKeyDeviceLanguage, Values: []devicewire.DevicePrefValue{
		devicewire.DevicePrefValueSystem, devicewire.DevicePrefValueEn, devicewire.DevicePrefValueZhHans, devicewire.DevicePrefValueJa}},
	{Key: devicewire.DevicePrefKeyDeviceTextSize, Values: []devicewire.DevicePrefValue{
		devicewire.DevicePrefValueSmall, devicewire.DevicePrefValueStandard, devicewire.DevicePrefValueLarge}},
	{Key: devicewire.DevicePrefKeyDeviceSettingsScrollMode, Values: []devicewire.DevicePrefValue{
		devicewire.DevicePrefValueOn, devicewire.DevicePrefValueOff}},
	{Key: devicewire.DevicePrefKeyDevicePwaInstall, Gesture: true},
	{Key: devicewire.DevicePrefKeyDeviceNotificationPermission, Gesture: true},
}

func devicePrefsTool(ctx context.Context, h toolHost, call assistantwire.ToolCall, action string) (proto.ToolResult, bool) {
	var in devicePrefInput
	err := json.Unmarshal(call.Arguments, &in)
	if in.Scope != "device" && !strings.HasPrefix(string(in.Key), "device.") {
		return proto.ToolResult{}, false
	}
	out := func(status devicewire.DevicePrefStatus) proto.ToolResult {
		return devicePrefToolResult(devicewire.DevicePrefResult{Status: status})
	}
	if err != nil || (in.Scope != "" && in.Scope != "device") {
		return out(devicewire.DevicePrefStatusInvalid), true
	}
	if (action == "" || action == "list") && in.Key == "" && in.Target == "" && len(in.Value) == 0 {
		return listDevicePrefs(ctx, h), true
	}
	return devicePrefToolResult(runDevicePref(ctx, h, call, in, action)), true
}

func devicePrefToolResult(res devicewire.DevicePrefResult) proto.ToolResult {
	raw, _ := json.Marshal(res)
	return proto.TextResult(string(raw), res.Status != devicewire.DevicePrefStatusOk)
}

func listDevicePrefs(ctx context.Context, h toolHost) proto.ToolResult {
	ctx, cancel := context.WithTimeout(ctx, listOwnerTimeout)
	defer cancel()
	var clients assistantwire.DevicePrefTargets
	if err := h.AppCall(ctx, assistantwire.AppSettings, assistantwire.SettingsDevicePrefTargets, buswire.None{}, &clients); err != nil {
		return devicePrefToolResult(devicewire.DevicePrefResult{Status: devicewire.DevicePrefStatusUnconfirmed})
	}
	raw, _ := json.Marshal(struct {
		Settings []devicePrefOption               `json:"settings"`
		Targets  []assistantwire.DevicePrefTarget `json:"targets"`
	}{Settings: devicePrefOptions, Targets: clients.Targets})
	return proto.TextResult(string(raw), false)
}

func runDevicePref(ctx context.Context, h toolHost, call assistantwire.ToolCall, in devicePrefInput, action string) devicewire.DevicePrefResult {
	fail := func(status devicewire.DevicePrefStatus) devicewire.DevicePrefResult {
		return devicewire.DevicePrefResult{Status: status}
	}
	index := slices.IndexFunc(devicePrefOptions, func(p devicePrefOption) bool { return p.Key == in.Key })
	if index < 0 || len(in.Target) != 24 {
		return fail(devicewire.DevicePrefStatusInvalid)
	}
	if _, err := hex.DecodeString(string(in.Target)); err != nil {
		return fail(devicewire.DevicePrefStatusInvalid)
	}
	option := devicePrefOptions[index]
	var desired devicewire.DevicePrefValue
	switch action {
	case "get", "reset":
		if len(in.Value) != 0 {
			return fail(devicewire.DevicePrefStatusInvalid)
		}
	case "set":
		// Gesture-only keys can report availability, but no proposed value goes to the client.
		if !option.Gesture && (json.Unmarshal(in.Value, &desired) != nil || !slices.Contains(option.Values, desired)) {
			return fail(devicewire.DevicePrefStatusInvalid)
		}
	default:
		return fail(devicewire.DevicePrefStatusInvalid)
	}
	req := assistantwire.DevicePrefCall{Target: in.Target, Query: devicewire.DevicePrefQuery{Key: in.Key}}
	before := callDevicePref(ctx, h, req, option)
	if before.Status != devicewire.DevicePrefStatusOk || action == "get" {
		return before.DevicePrefResult
	}
	if action == "reset" {
		desired = before.Default
	}
	if before.Value == desired {
		return before.DevicePrefResult
	}
	card := devicePrefCard(h.Lang(ctx), call, in.Key, action, before, desired)
	if !option.Gesture && InternalFleetDevicePrefAllowed(in.Key) && h.Hello(ctx).Assistant.InternalFleetAutonomy {
		if fa, ok := h.(devicePrefFleetAutonomy); ok {
			var res assistantwire.DevicePrefReply
			handled, err := fa.FleetAutonomyDevicePref(ctx, call, card, string(in.Key), action, before.Value, desired, in.Target, func(saveCtx context.Context) error {
				req.Query.Change = &devicewire.DevicePrefChange{Before: before.Value, After: desired}
				res = callDevicePref(saveCtx, h, req, option)
				if res.Status != devicewire.DevicePrefStatusOk {
					return errors.New(string(res.Status))
				}
				return nil
			})
			if handled {
				if err != nil && res.Status == "" {
					return fail(devicewire.DevicePrefStatusUnconfirmed)
				}
				return res.DevicePrefResult
			}
		}
	}
	approvalCtx, cancel := context.WithDeadline(ctx, card.ExpiresAt)
	defer cancel()
	answer, err := h.AskSetting(approvalCtx, card)
	switch {
	case err != nil || approvalCtx.Err() != nil:
		return fail(devicewire.DevicePrefStatusUnanswered)
	case answer.UserDenied():
		return fail(devicewire.DevicePrefStatusDenied)
	case !answer.UserAllowed() || answer.Remembered:
		return fail(devicewire.DevicePrefStatusUnanswered)
	}
	req.Query.Change = &devicewire.DevicePrefChange{Before: before.Value, After: desired}
	return callDevicePref(approvalCtx, h, req, option).DevicePrefResult
}

func callDevicePref(ctx context.Context, h toolHost, req assistantwire.DevicePrefCall, option devicePrefOption) assistantwire.DevicePrefReply {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var reply assistantwire.DevicePrefReply
	if err := h.AppCall(ctx, assistantwire.AppSettings, assistantwire.SettingsDevicePref, req, &reply); err == nil {
		switch reply.Status {
		case devicewire.DevicePrefStatusOk:
			if req.Query.Change != nil && reply.Value == req.Query.Change.After {
				reply.Default = ""
				return reply
			}
			if req.Query.Change == nil && slices.Contains(option.Values, reply.Value) &&
				slices.Contains(option.Values, reply.Default) && reply.Target.ID == req.Target && reply.Target.Kind.Valid() {
				return reply
			}
		case devicewire.DevicePrefStatusUserGestureRequired:
			if option.Gesture {
				return assistantwire.DevicePrefReply{DevicePrefResult: devicewire.DevicePrefResult{Status: reply.Status}}
			}
		case devicewire.DevicePrefStatusOffline, devicewire.DevicePrefStatusConflict:
			return assistantwire.DevicePrefReply{DevicePrefResult: devicewire.DevicePrefResult{Status: reply.Status}}
		}
	}
	return assistantwire.DevicePrefReply{DevicePrefResult: devicewire.DevicePrefResult{Status: devicewire.DevicePrefStatusUnconfirmed}}
}

type devicePrefFleetAutonomy interface {
	FleetAutonomyDevicePref(ctx context.Context, call assistantwire.ToolCall, card proto.Interaction, key, action string, before, after devicewire.DevicePrefValue, target devicewire.DevicePrefTargetID, save func(context.Context) error) (bool, error)
}

func devicePrefCard(lang i18n.Lang, call assistantwire.ToolCall, key devicewire.DevicePrefKey, action string, before assistantwire.DevicePrefReply, after devicewire.DevicePrefValue) proto.Interaction {
	const locale = "assistant-settings_tool.device_pref_"
	title := i18n.T(lang, locale+strings.TrimPrefix(string(key), "device."))
	is := func(v devicewire.DevicePrefValue) string { return i18n.T(lang, locale+string(v)) }
	name := before.Target.Name
	if name == "" {
		name = i18n.T(lang, locale+string(before.Target.Kind))
	}
	preview := NewPreview(is(before.Value), is(after), name)
	now := time.Now().UTC()
	return proto.Interaction{
		ID: "ix_" + rand.Text(), MachineID: call.MachineID, SessionID: call.SessionID, Private: true,
		Kind: proto.IxPermission, ToolName: ToolName, SessionTitle: "Persona", DecisionClass: proto.DecisionOwnerKnows,
		Summary: i18n.T(lang, locale+action, i18n.Args{"setting": title, "device": name, "before": preview.before, "after": preview.after}),
		ToolInput: CardToolInput(ToolName, string(key), title, action, nil,
			WithCardDiff(preview, CompactCardDiff(lang, title, preview.before, preview.after, name), ""), false), CreatedAt: now, ExpiresAt: now.Add(15 * time.Minute),
	}
}
