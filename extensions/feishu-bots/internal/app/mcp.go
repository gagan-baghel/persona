package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nwverse/persona-extensions/extensions/feishu-bots/internal/store"
	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
)

func (s *Service) handleMCPTools(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	switch method {
	case "call":
		var req wire.MCPToolCallParams
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, &ext.Error{Code: "invalid", Message: err.Error()}
		}
		switch req.Contribution.String() {
		case "feishubots_list":
			return s.toolList(json.RawMessage(req.Args))
		case "feishubots_upsert_bot", "feishubots_delete_bot", "feishubots_set_rule", "feishubots_join_meeting":
			return nil, &ext.Error{Code: wire.ErrorCodeUnsupported, Message: req.Contribution.String() + " is a write tool; use mcp_tools.describe + mcp_tools.do"}
		default:
			return nil, ext.NoContribution(req.Contribution.String())
		}

	case "describe":
		var req wire.MCPToolCallParams
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, &ext.Error{Code: "invalid", Message: err.Error()}
		}
		return s.describeWriteTool(req.Contribution.String(), json.RawMessage(req.Args))

	case "do":
		var req wire.MCPToolDoParams
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, &ext.Error{Code: "invalid", Message: err.Error()}
		}
		if req.RequestID == "" {
			return nil, &ext.Error{Code: "invalid", Message: "request_id is required"}
		}
		return s.doWriteTool(ctx, req.Contribution.String(), json.RawMessage(req.Args), req.RequestID.String())

	default:
		return nil, ext.UnknownMethod(ext.MCPToolsNamespace + "." + method)
	}
}

func (s *Service) describeWriteTool(name string, args json.RawMessage) (wire.MCPToolDescribeResult, error) {
	switch name {
	case "feishubots_upsert_bot":
		var in struct {
			BotID string `json:"bot_id"`
			Name  string `json:"name"`
		}
		if err := json.Unmarshal(args, &in); err != nil || strings.TrimSpace(in.BotID) == "" {
			return wire.MCPToolDescribeResult{}, &ext.Error{Code: "invalid", Message: "bot_id is required"}
		}
		label := strings.TrimSpace(in.Name)
		if label == "" {
			label = in.BotID
		}
		return wire.MCPToolDescribeResult{
			Summary: fmt.Sprintf("Create or update Feishu bot %q (%s) configuration and reconnect its long connection.", label, in.BotID),
		}, nil

	case "feishubots_delete_bot":
		var in struct {
			BotID string `json:"bot_id"`
		}
		if err := json.Unmarshal(args, &in); err != nil || strings.TrimSpace(in.BotID) == "" {
			return wire.MCPToolDescribeResult{}, &ext.Error{Code: "invalid", Message: "bot_id is required"}
		}
		return wire.MCPToolDescribeResult{
			Summary: fmt.Sprintf("Stop and delete Feishu bot %q along with its stored credentials and routes.", in.BotID),
		}, nil

	case "feishubots_set_rule":
		var in struct {
			BotID  string `json:"bot_id"`
			RuleID string `json:"rule_id"`
			ChatID string `json:"chat_id"`
			Mode   string `json:"mode"`
			Delete bool   `json:"delete"`
		}
		if err := json.Unmarshal(args, &in); err != nil || strings.TrimSpace(in.BotID) == "" || strings.TrimSpace(in.RuleID) == "" {
			return wire.MCPToolDescribeResult{}, &ext.Error{Code: "invalid", Message: "bot_id and rule_id are required"}
		}
		if in.Delete {
			return wire.MCPToolDescribeResult{
				Summary: fmt.Sprintf("Delete proactive rule %q from Feishu bot %q.", in.RuleID, in.BotID),
			}, nil
		}
		return wire.MCPToolDescribeResult{
			Summary: fmt.Sprintf("Save proactive rule %q (chat=%s, mode=%s) on Feishu bot %q.", in.RuleID, in.ChatID, in.Mode, in.BotID),
		}, nil

	case "feishubots_join_meeting":
		var in struct {
			BotID          string `json:"bot_id"`
			MeetingNo      string `json:"meeting_no"`
			LeaveMeetingID string `json:"leave_meeting_id"`
		}
		if err := json.Unmarshal(args, &in); err != nil || strings.TrimSpace(in.BotID) == "" {
			return wire.MCPToolDescribeResult{}, &ext.Error{Code: "invalid", Message: "bot_id is required"}
		}
		if strings.TrimSpace(in.LeaveMeetingID) != "" {
			return wire.MCPToolDescribeResult{
				Summary: fmt.Sprintf("Have Feishu bot %q leave meeting %s.", in.BotID, in.LeaveMeetingID),
			}, nil
		}
		if strings.TrimSpace(in.MeetingNo) == "" {
			return wire.MCPToolDescribeResult{
				Summary: fmt.Sprintf("List recent Feishu meetings for bot %q.", in.BotID),
			}, nil
		}
		return wire.MCPToolDescribeResult{
			Summary: fmt.Sprintf("Have Feishu bot %q join live Feishu meeting %s.", in.BotID, in.MeetingNo),
		}, nil

	default:
		return wire.MCPToolDescribeResult{}, ext.NoContribution(name)
	}
}

func (s *Service) doWriteTool(ctx context.Context, name string, args json.RawMessage, reqID string) (any, error) {
	if !s.dedupe("do:" + reqID) {
		return mcpJSON(map[string]any{"ok": true, "replayed": true, "request_id": reqID})
	}
	switch name {
	case "feishubots_upsert_bot":
		return s.toolUpsertBot(args)
	case "feishubots_delete_bot":
		return s.toolDeleteBot(args)
	case "feishubots_set_rule":
		return s.toolSetRule(args)
	case "feishubots_join_meeting":
		return s.toolJoinMeeting(ctx, args)
	default:
		return nil, ext.NoContribution(name)
	}
}

func mcpJSON(v any) (wire.MCPToolCallResult, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return wire.MCPToolCallResult{}, err
	}
	return wire.MCPToolCallResult{Text: string(b)}, nil
}

func (s *Service) toolList(args json.RawMessage) (any, error) {
	var in struct {
		BotID string `json:"bot_id"`
	}
	if len(args) > 0 {
		_ = json.Unmarshal(args, &in)
	}
	type botRow struct {
		store.BotConfig
		Connected bool   `json:"connected"`
		LastError string `json:"last_error,omitempty"`
		HasSecret bool   `json:"has_secret"`
	}
	bots := s.store.ListBots()
	var rows []botRow
	for _, b := range bots {
		if in.BotID != "" && b.ID != in.BotID {
			continue
		}
		hasSecret := b.AppSecret != ""
		row := botRow{BotConfig: b.Redacted(), HasSecret: hasSecret}
		if r := s.currentRunner(b.ID); r != nil {
			st := r.conn.State()
			row.Connected = st.Connected
			row.LastError = st.Error
		}
		rows = append(rows, row)
	}
	return mcpJSON(map[string]any{
		"bots":     rows,
		"meetings": s.store.ListMeetings(in.BotID),
	})
}

func (s *Service) toolUpsertBot(args json.RawMessage) (any, error) {
	var in struct {
		BotID                    string   `json:"bot_id"`
		Name                     *string  `json:"name"`
		Enabled                  *bool    `json:"enabled"`
		AppID                    *string  `json:"app_id"`
		AppSecret                *string  `json:"app_secret"`
		Domain                   *string  `json:"domain"`
		OwnerOpenID              *string  `json:"owner_open_id"`
		SystemPrompt             *string  `json:"system_prompt"`
		Space                    *string  `json:"space"`
		Launcher                 *string  `json:"launcher"`
		MachineID                *string  `json:"machine_id"`
		RouteMode                *string  `json:"route_mode"`
		PermitMode               *string  `json:"permit_mode"`
		DefaultShadow            *bool    `json:"default_shadow"`
		MeetingAutoJoin          *bool    `json:"meeting_auto_join"`
		MeetingAcceptInvites     *bool    `json:"meeting_accept_invites"`
		MeetingTitleKeywords     []string `json:"meeting_title_keywords"`
		MeetingExcludeKeywords   []string `json:"meeting_exclude_keywords"`
		MeetingCalendarUserToken *string  `json:"meeting_calendar_user_token"`
		MeetingGreeting          *string  `json:"meeting_greeting"`
		MeetingSummaryPrompt     *string  `json:"meeting_summary_prompt"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, &ext.Error{Code: "invalid", Message: err.Error()}
	}
	cfg, exists := s.store.GetBot(in.BotID)
	if !exists {
		cfg = store.BotConfig{
			ID:         in.BotID,
			Enabled:    true,
			Domain:     "feishu",
			RouteMode:  store.RoutePerThread,
			PermitMode: store.PermitAskOwner,
		}
	}
	if in.Name != nil {
		cfg.Name = *in.Name
	}
	if in.Enabled != nil {
		cfg.Enabled = *in.Enabled
	}
	if in.AppID != nil {
		cfg.AppID = *in.AppID
	}
	if in.AppSecret != nil {
		cfg.AppSecret = *in.AppSecret
	}
	if in.Domain != nil {
		cfg.Domain = *in.Domain
	}
	if in.OwnerOpenID != nil {
		cfg.OwnerOpenID = *in.OwnerOpenID
	}
	if in.SystemPrompt != nil {
		cfg.SystemPrompt = *in.SystemPrompt
	}
	if in.Space != nil {
		cfg.Space = *in.Space
	}
	if in.Launcher != nil {
		cfg.Launcher = *in.Launcher
	}
	if in.MachineID != nil {
		cfg.MachineID = *in.MachineID
	}
	if in.RouteMode != nil {
		cfg.RouteMode = *in.RouteMode
	}
	if in.PermitMode != nil {
		cfg.PermitMode = *in.PermitMode
	}
	if in.DefaultShadow != nil {
		cfg.DefaultShadow = *in.DefaultShadow
	}
	if in.MeetingAutoJoin != nil {
		cfg.Meeting.AutoJoin = *in.MeetingAutoJoin
	}
	if in.MeetingAcceptInvites != nil {
		cfg.Meeting.AcceptInvites = *in.MeetingAcceptInvites
	}
	if in.MeetingTitleKeywords != nil {
		cfg.Meeting.TitleKeywords = in.MeetingTitleKeywords
	}
	if in.MeetingExcludeKeywords != nil {
		cfg.Meeting.ExcludeKeywords = in.MeetingExcludeKeywords
	}
	if in.MeetingCalendarUserToken != nil {
		cfg.Meeting.CalendarUserToken = *in.MeetingCalendarUserToken
	}
	if in.MeetingGreeting != nil {
		cfg.Meeting.Greeting = *in.MeetingGreeting
	}
	if in.MeetingSummaryPrompt != nil {
		cfg.Meeting.SummaryPrompt = *in.MeetingSummaryPrompt
	}

	saved, err := s.store.UpsertBot(cfg)
	if err != nil {
		return nil, &ext.Error{Code: "invalid", Message: err.Error()}
	}
	s.syncAllRunners()
	return mcpJSON(map[string]any{"ok": true, "bot": saved.Redacted()})
}

func (s *Service) toolDeleteBot(args json.RawMessage) (any, error) {
	var in struct {
		BotID string `json:"bot_id"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, &ext.Error{Code: "invalid", Message: err.Error()}
	}
	deleted, err := s.store.DeleteBot(in.BotID)
	if err != nil {
		return nil, err
	}
	s.syncAllRunners()
	return mcpJSON(map[string]any{"ok": true, "deleted": deleted, "bot_id": in.BotID})
}

func (s *Service) toolSetRule(args json.RawMessage) (any, error) {
	var in struct {
		BotID              string `json:"bot_id"`
		RuleID             string `json:"rule_id"`
		Delete             bool   `json:"delete"`
		Name               string `json:"name"`
		ChatID             string `json:"chat_id"`
		ChatNamePattern    string `json:"chat_name_pattern"`
		ChatDescPattern    string `json:"chat_desc_pattern"`
		ChatExcludePattern string `json:"chat_exclude_pattern"`
		Pattern            string `json:"pattern"`
		Prompt             string `json:"prompt"`
		Mode               string `json:"mode"`
		Enabled            *bool  `json:"enabled"`
		TriggerOnJoin      bool   `json:"trigger_on_join"`
		IncludeBots        bool   `json:"include_bots"`
		CooldownSec        int    `json:"cooldown_sec"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, &ext.Error{Code: "invalid", Message: err.Error()}
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	rule := store.TriggerRule{
		ID:                 in.RuleID,
		Name:               in.Name,
		ChatID:             in.ChatID,
		ChatNamePattern:    in.ChatNamePattern,
		ChatDescPattern:    in.ChatDescPattern,
		ChatExcludePattern: in.ChatExcludePattern,
		Pattern:            in.Pattern,
		Prompt:             in.Prompt,
		Mode:               in.Mode,
		Enabled:            enabled,
		TriggerOnJoin:      in.TriggerOnJoin,
		IncludeBots:        in.IncludeBots,
		CooldownSec:        in.CooldownSec,
	}
	saved, err := s.store.UpsertRule(in.BotID, rule, in.Delete)
	if err != nil {
		return nil, &ext.Error{Code: "invalid", Message: err.Error()}
	}
	s.syncAllRunners()
	return mcpJSON(map[string]any{"ok": true, "bot_id": saved.ID, "rules": saved.Rules})
}

func (s *Service) toolJoinMeeting(ctx context.Context, args json.RawMessage) (any, error) {
	var in struct {
		BotID          string `json:"bot_id"`
		MeetingNo      string `json:"meeting_no"`
		Password       string `json:"password"`
		LeaveMeetingID string `json:"leave_meeting_id"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, &ext.Error{Code: "invalid", Message: err.Error()}
	}
	cfg, ok := s.store.GetBot(in.BotID)
	if !ok {
		return nil, &ext.Error{Code: "invalid", Message: fmt.Sprintf("bot %q not found", in.BotID)}
	}
	if strings.TrimSpace(in.LeaveMeetingID) != "" {
		if err := s.meeting.Leave(ctx, cfg.ID, in.LeaveMeetingID); err != nil {
			return nil, err
		}
		return mcpJSON(map[string]any{"ok": true, "left": in.LeaveMeetingID})
	}
	if strings.TrimSpace(in.MeetingNo) == "" {
		return mcpJSON(map[string]any{"meetings": s.store.ListMeetings(cfg.ID)})
	}
	client := s.clientFor(cfg)
	if client == nil {
		return nil, &ext.Error{Code: "invalid", Message: "bot is missing App ID / App Secret"}
	}
	rec, err := s.meeting.JoinByNumber(ctx, cfg, client, in.MeetingNo, in.Password, "Manual join")
	if err != nil {
		return nil, err
	}
	return mcpJSON(map[string]any{"ok": true, "meeting": rec})
}
