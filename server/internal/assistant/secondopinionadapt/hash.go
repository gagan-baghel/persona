package secondopinionadapt

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

type canonicalPlanTask struct {
	Title      string `json:"title"`
	Prompt     string `json:"prompt"`
	Machine    string `json:"machine"`
	Cwd        string `json:"cwd"`
	Launcher   string `json:"launcher"`
	Model      string `json:"model"`
	Effort     string `json:"effort"`
	Permission string `json:"permission"`
	Readonly   bool   `json:"readonly"`
}

type canonicalPlanHashPayload struct {
	Kind   string              `json:"kind"`
	PlanID string              `json:"plan_id"`
	Tasks  []canonicalPlanTask `json:"tasks"`
}

type canonicalDecisionOption struct {
	Label   string `json:"label"`
	LeadsTo string `json:"leads_to"`
}

type canonicalDecisionHashPayload struct {
	Kind          string                    `json:"kind"`
	TodoID        string                    `json:"todo_id"`
	AskedAt       string                    `json:"asked_at"`
	Title         string                    `json:"title"`
	Question      string                    `json:"question"`
	Headline      string                    `json:"headline"`
	Detail        string                    `json:"detail"`
	Recommend     string                    `json:"recommend"`
	WhyOwner      string                    `json:"why_owner"`
	CostOfWaiting string                    `json:"cost_of_waiting"`
	Options       []canonicalDecisionOption `json:"options"`
}

func marshalCanonicalJSON(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
}

func sha256Prefixed(raw []byte) string {
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// PlanContentHash returns the deterministic sha256:<64hex> content hash matching Web's planContentHash.
func PlanContentHash(plan assistantwire.SecondOpinionPlanInput) string {
	tasks := make([]canonicalPlanTask, len(plan.Tasks))
	for i, t := range plan.Tasks {
		perm := strings.TrimSpace(t.Permission)
		if perm == "default" {
			perm = ""
		}
		tasks[i] = canonicalPlanTask{
			Title:      strings.TrimSpace(t.Title),
			Prompt:     strings.TrimSpace(t.Prompt),
			Machine:    strings.TrimSpace(t.Machine),
			Cwd:        strings.TrimSpace(t.Cwd),
			Launcher:   strings.TrimSpace(t.Launcher),
			Model:      strings.TrimSpace(t.Model),
			Effort:     strings.TrimSpace(t.Effort),
			Permission: perm,
			Readonly:   t.Readonly,
		}
	}
	return sha256Prefixed(marshalCanonicalJSON(canonicalPlanHashPayload{
		Kind:   string(assistantwire.SecondOpinionKindPlan),
		PlanID: string(plan.PlanID),
		Tasks:  tasks,
	}))
}

// DecisionContentHash returns the deterministic sha256:<64hex> content hash matching Web's decisionContentHash.
func DecisionContentHash(dec assistantwire.SecondOpinionDecisionInput) string {
	askedAt := ""
	if !dec.AskedAt.IsZero() {
		askedAt = dec.AskedAt.UTC().Truncate(time.Second).Format(time.RFC3339)
	}
	opts := make([]canonicalDecisionOption, len(dec.Options))
	for i, o := range dec.Options {
		opts[i] = canonicalDecisionOption{
			Label:   strings.TrimSpace(o.Label),
			LeadsTo: strings.TrimSpace(o.LeadsTo),
		}
	}
	return sha256Prefixed(marshalCanonicalJSON(canonicalDecisionHashPayload{
		Kind:          string(assistantwire.SecondOpinionKindDecision),
		TodoID:        string(dec.TodoID),
		AskedAt:       askedAt,
		Title:         strings.TrimSpace(dec.Title),
		Question:      strings.TrimSpace(dec.Question),
		Headline:      strings.TrimSpace(dec.Headline),
		Detail:        strings.TrimSpace(dec.Detail),
		Recommend:     strings.TrimSpace(dec.Recommend),
		WhyOwner:      strings.TrimSpace(dec.WhyOwner),
		CostOfWaiting: strings.TrimSpace(dec.CostOfWaiting),
		Options:       opts,
	}))
}

func mergeDraftTasks(plan assistantwire.SecondOpinionPlanInput, drafts []assistantwire.SecondOpinionDraftTask) (assistantwire.SecondOpinionPlanInput, error) {
	if len(drafts) == 0 {
		return plan, nil
	}
	if len(drafts) != len(plan.Tasks) {
		return assistantwire.SecondOpinionPlanInput{}, fmt.Errorf("draft_tasks length %d does not match plan tasks length %d", len(drafts), len(plan.Tasks))
	}
	merged := plan
	merged.Tasks = make([]assistantwire.SecondOpinionPlanTaskInput, len(plan.Tasks))
	for i, orig := range plan.Tasks {
		d := drafts[i]
		orig.Title = d.Title
		orig.Prompt = d.Prompt
		orig.Machine = d.Machine
		orig.Cwd = d.Cwd
		orig.Launcher = d.Launcher
		orig.Model = d.Model
		orig.Effort = d.Effort
		orig.Permission = d.Permission
		orig.Readonly = d.Readonly
		merged.Tasks[i] = orig
	}
	return merged, nil
}

func writeOptionalField(b *strings.Builder, prefix, value string) {
	if value != "" {
		fmt.Fprintf(b, "%s%s\n", prefix, strings.TrimSpace(value))
	}
}

func writeDirection(b *strings.Builder, id assistantwire.SecondOpinionDirectionID, name, goal string) {
	if id != "" || name != "" {
		fmt.Fprintf(b, "Direction: %s (%s)\n", strings.TrimSpace(name), strings.TrimSpace(string(id)))
	}
	if g := strings.TrimSpace(goal); g != "" {
		fmt.Fprintf(b, "Direction Goal: %s\n", g)
	}
}

func finishDocument(b *strings.Builder, focus string) string {
	if f := strings.TrimSpace(focus); f != "" {
		fmt.Fprintf(b, "\n## Requested Focus\n%s\n", f)
	}
	return b.String()
}

func assemblePlanDocument(plan assistantwire.SecondOpinionPlanInput, focus string) string {
	var b strings.Builder
	b.WriteString("# Authoritative Task Plan\n")
	fmt.Fprintf(&b, "Plan ID: %s\n", plan.PlanID)
	writeDirection(&b, plan.DirectionID, plan.DirectionName, plan.DirectionGoal)
	if g := strings.TrimSpace(plan.UserGoal); g != "" {
		fmt.Fprintf(&b, "User Goal: %s\n", g)
	}
	for i, t := range plan.Tasks {
		fmt.Fprintf(&b, "\n## Task %d: %s\n", i+1, strings.TrimSpace(t.Title))
		fmt.Fprintf(&b, "- Machine: %s\n- Cwd: %s\n", strings.TrimSpace(t.Machine), strings.TrimSpace(t.Cwd))
		writeOptionalField(&b, "- Repo: ", t.Repo)
		if t.Launcher != "" || t.Model != "" || t.Effort != "" {
			fmt.Fprintf(&b, "- Execution: launcher=%s model=%s effort=%s\n", strings.TrimSpace(t.Launcher), strings.TrimSpace(t.Model), strings.TrimSpace(t.Effort))
		}
		fmt.Fprintf(&b, "- Permission: %s (readonly=%t)\n", strings.TrimSpace(t.Permission), t.Readonly)
		writeOptionalField(&b, "- Supervisor: ", t.Supervisor)
		writeOptionalField(&b, "- Goal: ", t.Goal)
		writeOptionalField(&b, "- Done When: ", t.DoneWhen)
		if len(t.WritePrefixes) > 0 {
			fmt.Fprintf(&b, "- Write Prefixes: %s\n", strings.Join(t.WritePrefixes, ", "))
		}
		if len(t.ChangedFiles) > 0 {
			fmt.Fprintf(&b, "- Changed Files: %s\n", strings.Join(t.ChangedFiles, ", "))
		}
		writeOptionalField(&b, "- Workspace: ", t.WorkspaceHint)
		writeOptionalField(&b, "- Context:\n", t.Context)
		fmt.Fprintf(&b, "- Prompt:\n%s\n", strings.TrimSpace(t.Prompt))
	}
	return finishDocument(&b, focus)
}

func buildUserPayload(assembled string, files []proto.WorktreeTrackedFile) string {
	if len(files) == 0 {
		return assembled
	}
	var b strings.Builder
	b.WriteString(assembled)
	b.WriteString("\n\n# Attached Git-Tracked Worktree Files (Read-Only Evidence)\n")
	for _, f := range files {
		trunc := ""
		if f.Truncated {
			trunc = " [TRUNCATED]"
		}
		fmt.Fprintf(&b, "\n## File: %s (sha256:%s, %d bytes%s)\n```\n%s\n```\n", f.Path, f.SHA256, f.BytesRead, trunc, f.Content)
	}
	return b.String()
}

func assembleDecisionDocument(dec assistantwire.SecondOpinionDecisionInput, focus string) string {
	var b strings.Builder
	b.WriteString("# Authoritative Owner Decision\n")
	fmt.Fprintf(&b, "Todo ID: %s\nTitle: %s\n", dec.TodoID, strings.TrimSpace(dec.Title))
	writeDirection(&b, dec.DirectionID, dec.DirectionName, dec.DirectionGoal)
	if n := strings.TrimSpace(dec.Notes); n != "" {
		fmt.Fprintf(&b, "Task Notes: %s\n", n)
	}
	if !dec.AskedAt.IsZero() {
		fmt.Fprintf(&b, "Asked At: %s\n", dec.AskedAt.UTC().Format(time.RFC3339))
	}
	writeOptionalField(&b, "Headline: ", dec.Headline)
	writeOptionalField(&b, "Question: ", dec.Question)
	writeOptionalField(&b, "Detail:\n", dec.Detail)
	writeOptionalField(&b, "Verdict: ", dec.Verdict)
	writeOptionalField(&b, "Summary: ", dec.Summary)
	writeOptionalField(&b, "Recommended Option: ", dec.Recommend)
	writeOptionalField(&b, "Why Owner Must Decide: ", dec.WhyOwner)
	writeOptionalField(&b, "Cost Of Waiting: ", dec.CostOfWaiting)
	writeOptionalField(&b, "Risk: ", dec.Risk)
	writeOptionalField(&b, "Current Standing: ", dec.Stands)
	writeOptionalField(&b, "Background: ", dec.Background)
	writeOptionalField(&b, "Follow-up Preview: ", dec.FollowUpPreview)
	if len(dec.Options) > 0 {
		b.WriteString("\n## Options\n")
		for i, o := range dec.Options {
			fmt.Fprintf(&b, "%d. %s", i+1, strings.TrimSpace(o.Label))
			if lt := strings.TrimSpace(o.LeadsTo); lt != "" {
				fmt.Fprintf(&b, " -> %s", lt)
			}
			b.WriteByte('\n')
		}
	}
	if len(dec.Reviews) > 0 {
		b.WriteString("\n## Recent Supervision Reviews\n")
		start := 0
		if len(dec.Reviews) > 5 {
			start = len(dec.Reviews) - 5
		}
		for _, r := range dec.Reviews[start:] {
			fmt.Fprintf(&b, "- [%s] verdict=%s", r.At.UTC().Format(time.RFC3339), strings.TrimSpace(r.Verdict))
			if reason := strings.TrimSpace(r.Reason); reason != "" {
				fmt.Fprintf(&b, " reason=%s", reason)
			}
			if note := strings.TrimSpace(r.Note); note != "" {
				fmt.Fprintf(&b, " note=%s", note)
			}
			b.WriteByte('\n')
		}
	}
	return finishDocument(&b, focus)
}
