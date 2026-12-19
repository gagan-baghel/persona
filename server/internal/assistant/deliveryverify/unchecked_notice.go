package deliveryverify

import (
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// UncheckedNotice renders the host-not-connected notice for every unverified PR
// check in a delivery verification report. It is pure presentation shared by the
// acceptance reply and the conclusion card.
func UncheckedNotice(lang i18n.Lang, report *assistantwire.DeliveryVerification) string {
	if report == nil {
		return ""
	}
	var notice strings.Builder
	for _, check := range report.Checks {
		if check.Kind == assistantwire.DeliveryCheckPR && check.Status == assistantwire.DeliveryUnverified &&
			check.Reason == repository.PRFollowupReasonHostNotConnected {
			if host, ok := repository.RemoteHost(check.URL); ok {
				notice.WriteString(i18n.T(lang, "assistant-reports.delivery_host_not_connected", i18n.Args{"pr": check.URL, "host": host}))
			}
		}
	}
	return notice.String()
}

// WithUncheckedPRs records acceptance-time observations for PRs the code host
// could not verify, even when the optional closeout report is absent or
// describes a different result. normalizeKey compares PR URLs the same way the
// root gate does.
func WithUncheckedPRs(report *assistantwire.DeliveryVerification, prs []string, normalizeKey func(string) string, now time.Time) *assistantwire.DeliveryVerification {
	if len(prs) == 0 {
		return report
	}
	result := assistantwire.DeliveryVerification{SchemaVersion: assistantwire.DeliveryVerificationSchemaVersion, CheckedAt: now}
	if report != nil {
		result = *report
		result.Checks = append([]assistantwire.DeliveryCheck(nil), report.Checks...)
	}
	for _, pr := range prs {
		check := assistantwire.DeliveryCheck{Kind: assistantwire.DeliveryCheckPR, Status: assistantwire.DeliveryUnverified,
			Reason: repository.PRFollowupReasonHostNotConnected, URL: pr, Subject: pr, ObservedAt: now,
			Summary: "This code platform was not verified."}
		index := -1
		for i, c := range result.Checks {
			if c.Kind == assistantwire.DeliveryCheckPR && normalizeKey(c.URL) == normalizeKey(pr) {
				index = i
				break
			}
		}
		if index < 0 {
			result.Checks = append(result.Checks, check)
		} else {
			result.Checks[index] = check
		}
	}
	return &result
}
