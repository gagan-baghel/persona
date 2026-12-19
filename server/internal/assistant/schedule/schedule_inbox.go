package schedule

import (
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

var errBadFolder = i18n.ErrEnglish("inbox-errors.bad_folder")

// Omitted fields keep the task's settings. An empty string resets a setting.
type taskInboxDestination struct {
	InboxSource *string `json:"inbox_source"`
	InboxFolder *string `json:"inbox_folder"`
}

func (d taskInboxDestination) present() bool {
	return d.InboxSource != nil || d.InboxFolder != nil
}

func (d taskInboxDestination) validate() error {
	if d.InboxSource != nil {
		*d.InboxSource = strings.TrimSpace(*d.InboxSource)
		if err := assistantwire.CheckInboxSourceLabel(*d.InboxSource); err != nil {
			return err
		}
	}
	if d.InboxFolder != nil {
		folder := assistantwire.NormalizeInboxFolder(*d.InboxFolder)
		if folder == "" && strings.TrimSpace(*d.InboxFolder) != "" {
			return errBadFolder
		}
		*d.InboxFolder = folder
	}
	return nil
}

func (d taskInboxDestination) apply(t *Task) {
	if d.InboxSource != nil {
		t.InboxSource = *d.InboxSource
	}
	if d.InboxFolder != nil {
		t.InboxFolder = *d.InboxFolder
	}
}
