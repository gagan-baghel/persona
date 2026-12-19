package webpublishadapt

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

const confirmCardTTL = 30 * time.Minute

type confirmCardSpec struct {
	interaction      proto.Interaction
	questionText     string
	publishLabel     string
	publishAutoLabel string
	declineLabel     string
}

func buildConfirmCard(
	lang i18n.Lang,
	now time.Time,
	caller resolvedCaller,
	title, summary string,
	targetID assistantwire.ArtifactID,
	submit assistantwire.ArtifactDraftSubmitResult,
) confirmCardSpec {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	ixID := "art_" + hex.EncodeToString(raw[:])

	publish := cardOption(lang, "artifacts.card_opt_publish", "artifacts.card_opt_publish_desc")
	decline := cardOption(lang, "artifacts.card_opt_decline", "artifacts.card_opt_decline_desc")
	opts := []proto.QuestionOption{publish}
	var auto proto.QuestionOption
	if submit.AllowAutoUpdateOptIn {
		if caller.SourceKind == assistantwire.ArtifactSourceAgentSession {
			auto = cardOption(lang, "artifacts.card_opt_publish_auto_agent", "artifacts.card_opt_publish_auto_agent_desc")
		} else {
			auto = cardOption(lang, "artifacts.card_opt_publish_auto", "artifacts.card_opt_publish_auto_desc")
		}
		opts = append(opts, auto)
	}
	opts = append(opts, decline)

	var md strings.Builder
	writeCardIntro(&md, lang, caller, title, summary, false)
	netLabel := i18n.T(lang, "artifacts.net_"+submit.NetworkLevel)
	dlLabel := i18n.T(lang, "artifacts.downloads_off")
	if submit.AllowDownloads {
		dlLabel = i18n.T(lang, "artifacts.downloads_on")
	}
	fmt.Fprintf(&md, "- %s\n- %s\n- %s\n- %s\n",
		i18n.T(lang, "artifacts.card_meta_files", i18n.Args{"count": submit.FileCount, "size": formatByteSize(submit.TotalBytes)}),
		i18n.T(lang, "artifacts.card_meta_network", i18n.Args{"level": netLabel}),
		i18n.T(lang, "artifacts.card_meta_downloads", i18n.Args{"state": dlLabel}),
		expiryMetaLine(lang, targetID, submit),
	)
	if submit.FallbackReason != "" {
		fmt.Fprintf(&md, "\n> %s\n", fallbackReasonText(lang, submit.FallbackReason))
	}
	if len(submit.Warnings) > 0 {
		md.WriteString("\n**" + i18n.T(lang, "artifacts.card_warnings_heading") + "**\n")
		for i, w := range submit.Warnings {
			if i >= 5 {
				break
			}
			switch w.Kind {
			case assistantwire.ArtifactWarningSecretSuspected:
				fmt.Fprintf(&md, "- %s (`%s`)\n", i18n.T(lang, "artifacts.card_warning_secret", i18n.Args{"file": w.File, "line": w.Line}), w.Snippet)
			default:
				fmt.Fprintf(&md, "- %s: %s\n", w.File, w.Message)
			}
		}
	}
	if submit.PreviewURL != "" {
		fmt.Fprintf(&md, "\n[%s](%s)\n", i18n.T(lang, "artifacts.card_open_preview"), submit.PreviewURL)
	}
	md.WriteString("\n" + i18n.T(lang, "artifacts.card_prompt"))

	questionText := md.String()
	toolInput, _ := json.Marshal(assistantwire.ArtifactConfirmCardPayload{
		DraftID:               submit.DraftID,
		Revision:              submit.Revision,
		ContentSHA256:         submit.ContentSHA256,
		PreviewURL:            submit.PreviewURL,
		Title:                 title,
		Summary:               summary,
		TargetArtifactID:      targetID,
		NetworkLevel:          submit.NetworkLevel,
		AllowDownloads:        submit.AllowDownloads,
		SuggestedExpiryDays:   submit.SuggestedExpiryDays,
		CurrentExpiresAt:      submit.CurrentExpiresAt,
		CurrentExpiryLongTerm: submit.CurrentExpiryLongTerm,
		AllowAutoUpdateOptIn:  submit.AllowAutoUpdateOptIn,
		FileCount:             submit.FileCount,
		TotalBytes:            submit.TotalBytes,
		FallbackReason:        submit.FallbackReason,
		Warnings:              submit.Warnings,
		SourceKind:            caller.SourceKind,
		SourceMachineID:       wireids.MachineID(caller.CanonMachine),
		SourceMachineName:     caller.MachineName,
		SourceSessionID:       wireids.SessionID(caller.SessionID),
		SourceSessionTitle:    caller.SessionTitle,
		SourceTodoID:          caller.TodoID,
		SourceTodoTitle:       caller.TodoTitle,
	})

	ix := proto.Interaction{
		ID:           ixID,
		Kind:         proto.IxQuestion,
		MachineID:    caller.CanonMachine,
		SessionID:    caller.SessionID,
		ToolName:     assistantwire.ArtifactToolName,
		ToolInput:    toolInput,
		Summary:      i18n.T(lang, "artifacts.card_summary", i18n.Args{"title": title}),
		Format:       "markdown",
		CanCancel:    true,
		NoHandBack:   true,
		OutwardWrite: true,
		CreatedAt:    now,
		ExpiresAt:    now.Add(confirmCardTTL),
		Questions: []proto.Question{{
			Header:   i18n.T(lang, "artifacts.card_header"),
			Question: questionText,
			Options:  opts,
		}},
	}
	return confirmCardSpec{
		interaction:      ix,
		questionText:     questionText,
		publishLabel:     publish.Label,
		publishAutoLabel: auto.Label,
		declineLabel:     decline.Label,
	}
}

func cardOption(lang i18n.Lang, label, description string) proto.QuestionOption {
	return proto.QuestionOption{Label: i18n.T(lang, label), Description: i18n.T(lang, description)}
}

func writeCardIntro(md *strings.Builder, lang i18n.Lang, caller resolvedCaller, title, summary string, stateWrite bool) {
	fmt.Fprintf(md, "**%s**\n\n", escapeMarkdownInline(title))
	isAgent := caller.SourceKind == assistantwire.ArtifactSourceAgentSession
	if isAgent {
		session, machine := escapeMarkdownInline(caller.SessionTitle), escapeMarkdownInline(caller.MachineName)
		var suffix string
		switch {
		case session == "" && machine == "":
			suffix = "_generic"
		case session == "":
			suffix = "_no_title"
		case machine == "":
			suffix = "_no_machine"
		}
		key := "artifacts.card_agent_origin" + suffix
		if stateWrite {
			key = "artifacts.state_card_agent_origin" + suffix
		}
		fmt.Fprintf(md, "%s\n\n", i18n.T(lang, key, i18n.Args{"session": session, "machine": machine}))
	}
	if summary != "" {
		fmt.Fprintf(md, "%s\n\n", escapeMarkdownInline(summary))
	}
	if isAgent && caller.TodoTitle != "" {
		fmt.Fprintf(md, "- %s\n", i18n.T(lang, "artifacts.card_meta_task", i18n.Args{"task": escapeMarkdownInline(caller.TodoTitle)}))
	}
}

func expiryLabel(lang i18n.Lang, days int) string {
	switch days {
	case 0:
		return i18n.T(lang, "artifacts.expiry_long_term")
	case 1:
		return i18n.T(lang, "artifacts.expiry_1d")
	case 30:
		return i18n.T(lang, "artifacts.expiry_30d")
	default:
		return i18n.T(lang, "artifacts.expiry_7d")
	}
}

func currentExpiryLabel(lang i18n.Lang, submit assistantwire.ArtifactDraftSubmitResult) string {
	if submit.CurrentExpiryLongTerm {
		return expiryLabel(lang, 0)
	}
	if !submit.CurrentExpiresAt.IsZero() {
		return submit.CurrentExpiresAt.UTC().Format("2006-01-02 15:04 UTC")
	}
	return ""
}

func expiryMetaLine(lang i18n.Lang, targetID assistantwire.ArtifactID, submit assistantwire.ArtifactDraftSubmitResult) string {
	if targetID == "" {
		return i18n.T(lang, "artifacts.card_meta_expiry", i18n.Args{"expiry": expiryLabel(lang, submit.SuggestedExpiryDays)})
	}
	cur := currentExpiryLabel(lang, submit)
	if submit.SuggestedExpiryDays == assistantwire.ArtifactExpiryKeepCurrent ||
		(submit.CurrentExpiryLongTerm && submit.SuggestedExpiryDays == 0) {
		if cur != "" {
			return i18n.T(lang, "artifacts.card_meta_expiry_keep", i18n.Args{"current": cur})
		}
		return i18n.T(lang, "artifacts.card_meta_expiry_keep_generic")
	}
	next := expiryLabel(lang, submit.SuggestedExpiryDays)
	if cur != "" {
		return i18n.T(lang, "artifacts.card_meta_expiry_change", i18n.Args{"from": cur, "to": next})
	}
	return i18n.T(lang, "artifacts.card_meta_expiry_change_generic", i18n.Args{"to": next})
}

func fallbackReasonText(lang i18n.Lang, reason string) string {
	switch reason {
	case "conversation_changed":
		return i18n.T(lang, "artifacts.fallback_conversation_changed")
	case "network_escalated":
		return i18n.T(lang, "artifacts.fallback_network_escalated")
	case "downloads_escalated":
		return i18n.T(lang, "artifacts.fallback_downloads_escalated")
	case "secret_warning":
		return i18n.T(lang, "artifacts.fallback_secret_warning")
	case "globally_paused":
		return i18n.T(lang, "artifacts.fallback_globally_paused")
	default:
		return i18n.T(lang, "artifacts.fallback_generic")
	}
}

func escapeMarkdownInline(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ", "[", "\\[", "]", "\\]").Replace(strings.TrimSpace(s))
}

func formatByteSize(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
}

type stateConfirmCardSpec struct {
	interaction  proto.Interaction
	questionText string
	confirmLabel string
	declineLabel string
}

func buildStateConfirmCard(
	lang i18n.Lang,
	now time.Time,
	caller resolvedCaller,
	op assistantwire.ArtifactStateOp,
	pendingID assistantwire.ArtifactStatePendingID,
	artifactID assistantwire.ArtifactID,
	title, key string,
	valueBytes int,
	valuePreview string,
) stateConfirmCardSpec {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	ixID := "artstate_" + hex.EncodeToString(raw[:])

	displayTitle := cmp.Or(strings.TrimSpace(title), string(artifactID))
	action := string(op)
	confirmKey := "artifacts.state_card_opt_confirm_" + action
	confirm := cardOption(lang, confirmKey, confirmKey+"_desc")
	decline := cardOption(lang, "artifacts.state_card_opt_decline", "artifacts.state_card_opt_decline_desc")

	var md strings.Builder
	writeCardIntro(&md, lang, caller, displayTitle, "", true)
	fmt.Fprintf(&md, "- %s\n", i18n.T(lang, "artifacts.state_card_meta_key", i18n.Args{"key": escapeMarkdownInline(key)}))
	if op != assistantwire.ArtifactStateOpDelete {
		fmt.Fprintf(&md, "- %s\n", i18n.T(lang, "artifacts.state_card_meta_size", i18n.Args{"size": formatByteSize(int64(valueBytes))}))
		if valuePreview != "" {
			fence := safeCodeFence(valuePreview)
			fmt.Fprintf(&md, "\n%s\n%sjson\n%s\n%s\n", i18n.T(lang, "artifacts.state_card_meta_value"), fence, valuePreview, fence)
			if len(valuePreview) < valueBytes {
				fmt.Fprintf(&md, "\n_%s_\n", i18n.T(lang, "artifacts.state_card_value_truncated", i18n.Args{
					"shown": formatByteSize(int64(len(valuePreview))),
					"total": formatByteSize(int64(valueBytes)),
				}))
			}
		}
	}
	md.WriteString("\n" + i18n.T(lang, "artifacts.state_card_prompt_"+action))
	questionText := md.String()

	toolInput, _ := json.Marshal(assistantwire.ArtifactStateConfirmCardPayload{
		Kind:               assistantwire.ArtifactConfirmCardKindStateWrite,
		PendingID:          pendingID,
		ArtifactID:         artifactID,
		ArtifactTitle:      displayTitle,
		Op:                 op,
		Scope:              assistantwire.ArtifactStateScopePublicRead,
		Key:                key,
		ValueBytes:         valueBytes,
		SourceKind:         caller.SourceKind,
		SourceMachineID:    wireids.MachineID(caller.CanonMachine),
		SourceMachineName:  caller.MachineName,
		SourceSessionID:    wireids.SessionID(caller.SessionID),
		SourceSessionTitle: caller.SessionTitle,
		SourceTodoID:       caller.TodoID,
		SourceTodoTitle:    caller.TodoTitle,
	})

	ix := proto.Interaction{
		ID:           ixID,
		Kind:         proto.IxQuestion,
		MachineID:    caller.CanonMachine,
		SessionID:    caller.SessionID,
		ToolName:     assistantwire.ArtifactToolName,
		ToolInput:    toolInput,
		Summary:      i18n.T(lang, "artifacts.state_card_summary_"+action, i18n.Args{"title": displayTitle}),
		Format:       "markdown",
		CanCancel:    true,
		NoHandBack:   true,
		OutwardWrite: true,
		CreatedAt:    now,
		ExpiresAt:    now.Add(confirmCardTTL),
		Questions: []proto.Question{{
			Header:   i18n.T(lang, "artifacts.state_card_header_"+action),
			Question: questionText,
			Options:  []proto.QuestionOption{confirm, decline},
		}},
	}
	return stateConfirmCardSpec{
		interaction:  ix,
		questionText: questionText,
		confirmLabel: confirm.Label,
		declineLabel: decline.Label,
	}
}

func safeCodeFence(s string) string {
	maxRun := 0
	cur := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '`' {
			cur++
			if cur > maxRun {
				maxRun = cur
			}
		} else {
			cur = 0
		}
	}
	if maxRun < 3 {
		return "```"
	}
	return strings.Repeat("`", maxRun+1)
}

// buildGuestAppendConfirmCard is the owner's card for turning a page's guest-append scope on: it says in plain words
// that anyone with the link could add entries everyone sees, and the caps on them. It is an OutwardWrite question card
// on the same pending-change path as a public-read write, so no model can answer it.
func buildGuestAppendConfirmCard(
	lang i18n.Lang,
	now time.Time,
	caller resolvedCaller,
	pendingID assistantwire.ArtifactStatePendingID,
	artifactID assistantwire.ArtifactID,
	title string,
	limits assistantwire.ArtifactGuestAppendLimits,
) stateConfirmCardSpec {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	ixID := "artstate_" + hex.EncodeToString(raw[:])

	displayTitle := cmp.Or(strings.TrimSpace(title), string(artifactID))
	confirm := cardOption(lang, "artifacts.guest_card_opt_confirm", "artifacts.guest_card_opt_confirm_desc")
	decline := cardOption(lang, "artifacts.state_card_opt_decline", "artifacts.guest_card_opt_decline_desc")

	var md strings.Builder
	writeCardIntro(&md, lang, caller, displayTitle, "", true)
	fmt.Fprintf(&md, "- %s\n", i18n.T(lang, "artifacts.guest_card_meta_limits", i18n.Args{
		"size":  formatByteSize(int64(limits.MaxValueBytes)),
		"count": limits.MaxEntries,
		"total": formatByteSize(limits.MaxBytes),
	}))
	md.WriteString("\n" + i18n.T(lang, "artifacts.guest_card_prompt"))
	questionText := md.String()

	toolInput, _ := json.Marshal(assistantwire.ArtifactStateConfirmCardPayload{
		Kind:               assistantwire.ArtifactConfirmCardKindStateWrite,
		PendingID:          pendingID,
		ArtifactID:         artifactID,
		ArtifactTitle:      displayTitle,
		Op:                 assistantwire.ArtifactStateOpEnableGuestAppend,
		Scope:              assistantwire.ArtifactStateScopeGuestAppend,
		SourceKind:         caller.SourceKind,
		SourceMachineID:    wireids.MachineID(caller.CanonMachine),
		SourceMachineName:  caller.MachineName,
		SourceSessionID:    wireids.SessionID(caller.SessionID),
		SourceSessionTitle: caller.SessionTitle,
		SourceTodoID:       caller.TodoID,
		SourceTodoTitle:    caller.TodoTitle,
	})
	ix := proto.Interaction{
		ID:           ixID,
		Kind:         proto.IxQuestion,
		MachineID:    caller.CanonMachine,
		SessionID:    caller.SessionID,
		ToolName:     assistantwire.ArtifactToolName,
		ToolInput:    toolInput,
		Summary:      i18n.T(lang, "artifacts.guest_card_summary", i18n.Args{"title": displayTitle}),
		Format:       "markdown",
		CanCancel:    true,
		NoHandBack:   true,
		OutwardWrite: true,
		CreatedAt:    now,
		ExpiresAt:    now.Add(confirmCardTTL),
		Questions: []proto.Question{{
			Header:   i18n.T(lang, "artifacts.guest_card_header"),
			Question: questionText,
			Options:  []proto.QuestionOption{confirm, decline},
		}},
	}
	return stateConfirmCardSpec{interaction: ix, questionText: questionText, confirmLabel: confirm.Label, declineLabel: decline.Label}
}
