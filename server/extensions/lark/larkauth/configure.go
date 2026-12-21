package larkauth

import "github.com/nwverse/persona/server/extensions/lark/larkauth/internal/wire"

// RedirectResult decides whether the owner needs the device flow or manual setup.
func RedirectResult(page string, rep Configuration) RedirectReport {
	var out RedirectReport
	if page != "" {
		out.ConsoleURL = page + "/safe"
	}
	switch {
	case rep.Skipped && rep.Issue == wire.IssueNoApp:
		out.Detail = "no app to configure"
	case rep.Skipped:
		out.MissingPatch = true
		out.Detail = "a private deployment: its console is not configured from here"
	case rep.Issue == wire.IssuePatchScope:
		out.MissingPatch = true
		out.Detail = string(rep.Issue)
	default:
		out.Configured = rep.Configured
		out.Published = rep.Published
		out.Awaiting = rep.Issue == wire.IssueUnderReview
		// Only the classified issue is safe to log. An upstream message
		// may contain part of the request.
		if !rep.Issue.Valid() {
			out.Detail = "unknown configuration issue"
		} else if !out.Awaiting {
			out.Detail = string(rep.Issue)
		}
	}
	return out
}
