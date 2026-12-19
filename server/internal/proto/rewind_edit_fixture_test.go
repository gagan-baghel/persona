package proto

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type rewindEditFixtureInput struct {
	ViewerRole string `json:"viewer_role"`
	Session    struct {
		SessionID           string               `json:"session_id"`
		Assistant           bool                 `json:"assistant"`
		Agent               string               `json:"agent"`
		SourceKind          *string              `json:"source_kind"`
		IsSubagent          bool                 `json:"is_subagent"`
		Guest               bool                 `json:"guest"`
		Archived            bool                 `json:"archived"`
		ReadOnly            bool                 `json:"read_only"`
		State               string               `json:"state"`
		Starting            bool                 `json:"starting"`
		PendingInteractions int                  `json:"pending_interactions"`
		HasQueuedMessages   bool                 `json:"has_queued_messages"`
		HasPendingInput     bool                 `json:"has_pending_input"`
		Switching           bool                 `json:"switching"`
		LocalSending        bool                 `json:"local_sending"`
		Capabilities        *SessionCapabilities `json:"capabilities"`
	} `json:"session"`
	Item struct {
		ID             string `json:"id"`
		Role           string `json:"role"`
		Kind           string `json:"kind"`
		Text           string `json:"text"`
		HasImages      bool   `json:"has_images"`
		ImageOnly      bool   `json:"image_only"`
		Queued         bool   `json:"queued"`
		Wake           bool   `json:"wake"`
		From           string `json:"from"`
		Injected       bool   `json:"injected"`
		SourceKind     string `json:"source_kind"`
		BeforeCompact  bool   `json:"before_compact"`
		RetiredSegment bool   `json:"retired_segment"`
	} `json:"item"`
}

type rewindEditFixtureExpected struct {
	ShowEditAction bool    `json:"show_edit_action"`
	ActionLabel    string  `json:"action_label"`
	CanEditInPlace bool    `json:"can_edit_in_place"`
	CanRewind      bool    `json:"can_rewind"`
	CanRewindCode  bool    `json:"can_rewind_code"`
	BlockReason    *string `json:"block_reason"`
	ConfirmNotice  *string `json:"confirm_notice"`
}

type rewindEditFixtureCase struct {
	Name        string                    `json:"name"`
	Description string                    `json:"description"`
	Input       rewindEditFixtureInput    `json:"input"`
	Expected    rewindEditFixtureExpected `json:"expected"`
}

type rewindEditFixtureDoc struct {
	Version int                     `json:"version"`
	Cases   []rewindEditFixtureCase `json:"cases"`
}

func readEligibilityFixtureDoc(t *testing.T, path string) rewindEditFixtureDoc {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc rewindEditFixtureDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	if doc.Version != 1 || len(doc.Cases) == 0 {
		t.Fatalf("unexpected fixture %s version=%d cases=%d", path, doc.Version, len(doc.Cases))
	}
	return doc
}

func evalRewindEditFixture(in rewindEditFixtureInput, allowAssistantOffline bool) rewindEditFixtureExpected {
	strPtr := func(s string) *string { return &s }
	s := in.Session
	it := in.Item
	caps := s.Capabilities
	var got rewindEditFixtureExpected
	if s.Archived {
		got.ActionLabel, got.BlockReason = "none", strPtr("archived")
		return got
	}
	if in.ViewerRole != "full" || s.ReadOnly || (caps != nil && !caps.Send) {
		got.ActionLabel, got.BlockReason = "none", strPtr("read_only")
		return got
	}
	if s.Guest {
		got.ShowEditAction, got.ActionLabel, got.BlockReason = true, "edit_as_new", strPtr("guest")
		return got
	}
	isUser := it.Role == "user" && !it.Queued && !it.Wake && it.From == "" && !it.Injected && it.SourceKind == "" && (it.Kind == KindText || it.ImageOnly)
	if !isUser {
		got.ActionLabel, got.BlockReason = "none", strPtr("non_user_item")
		return got
	}
	rewindSupported := false
	switch {
	case s.IsSubagent || strings.Contains(s.SessionID, "@"):
		rewindSupported = false
	case s.Assistant:
		rewindSupported = caps != nil && caps.Rewind != nil && *caps.Rewind
	case caps != nil && caps.Rewind != nil:
		rewindSupported = *caps.Rewind
	default:
		rewindSupported = s.SourceKind == nil && (s.Agent == "" || s.Agent == "claude")
	}
	if !rewindSupported {
		if it.ImageOnly {
			got.ActionLabel, got.BlockReason = "none", strPtr("unsupported")
			return got
		}
		got.ShowEditAction, got.ActionLabel, got.BlockReason = true, "edit_as_new", strPtr("unsupported")
		return got
	}
	if it.RetiredSegment {
		got.ShowEditAction = !it.ImageOnly
		if it.ImageOnly {
			got.ActionLabel = "none"
		} else {
			got.ActionLabel = "edit_as_new"
		}
		got.BlockReason = strPtr("retired_segment")
		return got
	}
	if it.BeforeCompact {
		got.ShowEditAction = !it.ImageOnly
		if it.ImageOnly {
			got.ActionLabel = "none"
		} else {
			got.ActionLabel = "edit_as_new"
		}
		got.BlockReason = strPtr("before_compact")
		return got
	}
	blockTransient := func(reason string) rewindEditFixtureExpected {
		got.ShowEditAction = !it.ImageOnly
		if it.ImageOnly {
			got.ActionLabel = "none"
		} else {
			got.ActionLabel = "edit"
		}
		got.BlockReason = strPtr(reason)
		return got
	}
	if allowAssistantOffline {
		switch {
		case !s.Assistant && (s.State == "offline" || s.Starting):
			return blockTransient("offline")
		case s.Switching:
			return blockTransient("switching")
		case s.State == "needs_you" || s.PendingInteractions > 0:
			return blockTransient("needs_you")
		case s.State == "working" || s.LocalSending || (s.Assistant && s.Starting):
			return blockTransient("working")
		case s.HasQueuedMessages || s.HasPendingInput:
			return blockTransient("queued")
		}
	} else {
		switch {
		case s.State == "offline" || s.Starting:
			return blockTransient("offline")
		case s.Switching:
			return blockTransient("switching")
		case s.State == "needs_you" || s.PendingInteractions > 0:
			return blockTransient("needs_you")
		case s.State == "working" || s.LocalSending:
			return blockTransient("working")
		case s.HasQueuedMessages || s.HasPendingInput:
			return blockTransient("queued")
		}
	}
	canCode := false
	if !s.Assistant {
		if caps != nil && caps.RewindCode != nil {
			canCode = *caps.RewindCode
		} else {
			canCode = caps == nil || caps.Rewind == nil || !*caps.Rewind
		}
	}
	notice := "agent_conversation"
	if s.Assistant {
		notice = "assistant_baseline"
	}
	editInPlace := caps != nil && caps.EditInPlace
	if it.ImageOnly {
		got.ActionLabel = "none"
		got.CanRewind = editInPlace
		if editInPlace {
			got.CanRewindCode = canCode
			got.ConfirmNotice = strPtr(notice)
		}
		got.BlockReason = strPtr("image_only")
		return got
	}
	if it.HasImages && !editInPlace {
		got.ShowEditAction = true
		got.ActionLabel = "edit_as_new"
		got.CanRewind = true
		got.CanRewindCode = canCode
		got.BlockReason = strPtr("images_unsupported")
		got.ConfirmNotice = strPtr(notice)
		return got
	}
	got.ShowEditAction = true
	got.ActionLabel = "edit"
	got.CanEditInPlace = true
	got.CanRewind = true
	got.CanRewindCode = canCode
	got.ConfirmNotice = strPtr(notice)
	return got
}

func TestRewindEditEligibilityFixtures(t *testing.T) {
	path := filepath.Join("..", "..", "..", "spec", "fixtures", "rewind-edit", "eligibility.json")
	doc := readEligibilityFixtureDoc(t, path)
	for _, tc := range doc.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			if got := evalRewindEditFixture(tc.Input, false); !reflect.DeepEqual(got, tc.Expected) {
				t.Fatalf("got %+v, want %+v", got, tc.Expected)
			}
		})
	}
}

func TestRewindEditAssistantOfflineOverlayFixtures(t *testing.T) {
	basePath := filepath.Join("..", "..", "..", "spec", "fixtures", "rewind-edit", "eligibility.json")
	overPath := filepath.Join("..", "..", "..", "spec", "fixtures", "rewind-edit", "assistant-offline", "eligibility.json")
	base := readEligibilityFixtureDoc(t, basePath)
	over := readEligibilityFixtureDoc(t, overPath)
	byName := make(map[string]rewindEditFixtureCase, len(over.Cases))
	for _, tc := range over.Cases {
		byName[tc.Name] = tc
	}
	merged := make([]rewindEditFixtureCase, 0, len(base.Cases)+len(over.Cases))
	seen := make(map[string]bool, len(base.Cases))
	for _, tc := range base.Cases {
		seen[tc.Name] = true
		if rep, ok := byName[tc.Name]; ok {
			merged = append(merged, rep)
		} else {
			merged = append(merged, tc)
		}
	}
	for _, tc := range over.Cases {
		if !seen[tc.Name] {
			merged = append(merged, tc)
		}
	}
	for _, tc := range merged {
		t.Run(tc.Name, func(t *testing.T) {
			got := evalRewindEditFixture(tc.Input, true)
			if !reflect.DeepEqual(got, tc.Expected) {
				t.Fatalf("got %+v, want %+v", got, tc.Expected)
			}
		})
	}
}

func TestRewindEditBranchViewFixturesRoundTrip(t *testing.T) {
	path := filepath.Join("..", "..", "..", "spec", "fixtures", "rewind-edit", "branch_view.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc struct {
		Version int `json:"version"`
		Cases   []struct {
			Name  string `json:"name"`
			Input struct {
				ActiveItems  []Item          `json:"active_items"`
				TailBranches []BranchSummary `json:"tail_branches"`
			} `json:"input"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	if doc.Version != 1 || len(doc.Cases) == 0 {
		t.Fatalf("unexpected fixture version=%d cases=%d", doc.Version, len(doc.Cases))
	}
	for _, tc := range doc.Cases {
		for _, it := range tc.Input.ActiveItems {
			if it.BranchGroup == nil {
				continue
			}
			if it.BranchGroup.GroupID == "" || it.BranchGroup.Total != len(it.BranchGroup.Versions) {
				t.Errorf("%s: invalid branch_group %+v", tc.Name, it.BranchGroup)
			}
			for _, v := range it.BranchGroup.Versions {
				if v.Kind != "" && !v.Kind.Valid() {
					t.Errorf("%s: invalid version kind %q", tc.Name, v.Kind)
				}
				if v.Source != "" && !v.Source.Valid() {
					t.Errorf("%s: invalid version source %q", tc.Name, v.Source)
				}
			}
		}
		for _, b := range tc.Input.TailBranches {
			if b.BranchID == "" || !b.Kind.Valid() || !b.Source.Valid() {
				t.Errorf("%s: invalid tail branch %+v", tc.Name, b)
			}
		}
	}
}
