package kbtools

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/kbwire"
)

type writeInspectKey struct{}

// WithWriteInspect attaches a knowledge-base write inspector to ctx. It returns any sensitive information categories
// detected in the write text so kb_update can preserve them as entity metadata, or a refusal error when blocked.
func WithWriteInspect(ctx context.Context, inspect func(text string) ([]string, error)) context.Context {
	return context.WithValue(ctx, writeInspectKey{}, inspect)
}

// WriteInspectOf returns the attached knowledge-base write inspector, or nil.
func WriteInspectOf(ctx context.Context) func(text string) ([]string, error) {
	inspect, _ := ctx.Value(writeInspectKey{}).(func(text string) ([]string, error))
	return inspect
}

// UpdateWriteText is the words a kb_update writes (names, notes, summaries, log lines, profile items and retire
// reasons), not its ids, links or settings. The conversation write check runs these words through the policy.
func UpdateWriteText(args json.RawMessage) string {
	var u kbwire.Update
	if json.Unmarshal(args, &u) != nil {
		return ""
	}
	parts := []string{u.Name, u.Status, u.Goal, u.MyRole, u.Note, u.Summary, u.Log, u.Source}
	if u.Pinned != nil {
		parts = append(parts, *u.Pinned)
	}
	if u.CommunicationStyle != nil {
		parts = append(parts, *u.CommunicationStyle)
	}
	parts = append(parts, u.Aliases...)
	parts = append(parts, u.Tags...)
	// Extra UserUpdate text fields (retire reasons, source URLs, milestones, relations) must pass the same write check.
	var extra struct {
		RetireMemory []struct {
			Reason string `json:"reason"`
		} `json:"retire_memory"`
		SourceURLs []string `json:"source_urls"`
		Milestones []struct {
			Title  string `json:"title"`
			Target string `json:"target"`
		} `json:"milestones"`
		Milestone *struct {
			Title  *string `json:"title"`
			Target *string `json:"target"`
		} `json:"milestone"`
		RelationsAdd []struct {
			Basis  string `json:"basis"`
			Source string `json:"source"`
		} `json:"relations_add"`
	}
	if json.Unmarshal(args, &extra) == nil {
		for _, r := range extra.RetireMemory {
			parts = append(parts, r.Reason)
		}
		parts = append(parts, extra.SourceURLs...)
		for _, m := range extra.Milestones {
			parts = append(parts, m.Title, m.Target)
		}
		if extra.Milestone != nil {
			if extra.Milestone.Title != nil {
				parts = append(parts, *extra.Milestone.Title)
			}
			if extra.Milestone.Target != nil {
				parts = append(parts, *extra.Milestone.Target)
			}
		}
		for _, relation := range extra.RelationsAdd {
			parts = append(parts, relation.Basis, relation.Source)
		}
	}
	if p := u.Profile; p != nil {
		for _, items := range [][]kbwire.ProfileItem{p.Facts, p.Views, p.Inferences} {
			for _, it := range items {
				parts = append(parts, it.Text, it.Basis)
				parts = append(parts, it.Sources...)
			}
		}
		for _, c := range p.Commitments {
			parts = append(parts, c.Text)
			parts = append(parts, c.Sources...)
		}
	}
	var b strings.Builder
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			b.WriteString(p)
			b.WriteByte('\n')
		}
	}
	return strings.TrimSpace(b.String())
}
