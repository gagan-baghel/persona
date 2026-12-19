package keptwatch

import (
	"cmp"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

type QuietCaller struct {
	rateKey      string
	defaultFrom  string
	defaultTitle string
	scoped       bool
	isExtension  bool
}

type QuietMessageError struct {
	status     int
	code       string
	message    string
	retryAfter int
}

func (e *QuietMessageError) Error() string { return e.message }

func AuthorizeQuietMessageHTTP(r *http.Request) (QuietCaller, *QuietMessageError) {
	role := r.Header.Get(assistantwire.RoleHeader)
	extID := strings.TrimSpace(r.Header.Get(assistantwire.ExtensionHeader))
	devID := strings.TrimSpace(r.Header.Get(assistantwire.DeviceIDHeader))
	devName := strings.TrimSpace(r.Header.Get(assistantwire.DeviceNameHeader))

	switch {
	case (role == "" || role == "full") && extID == "":
		return QuietCaller{
			rateKey:      "api:" + cmp.Or(devID, "master"),
			defaultFrom:  "external:api",
			defaultTitle: "External",
		}, nil
	case role == "extension" && extID != "":
		return QuietCaller{
			rateKey:      "ext:" + extID,
			defaultFrom:  "external:ext:" + extID,
			defaultTitle: cmp.Or(devName, extID),
			scoped:       true,
			isExtension:  true,
		}, nil
	case role == "scoped" && extID == "":
		return QuietCaller{
			rateKey:      "scoped:" + cmp.Or(devID, devName, "device"),
			defaultFrom:  "external:api",
			defaultTitle: cmp.Or(devName, "External"),
			scoped:       true,
		}, nil
	case role == "answer" || role == "readonly":
		return QuietCaller{}, &QuietMessageError{
			status:  http.StatusForbidden,
			code:    "full_access_required",
			message: "full access or conversations.quiet_write scope is required to post quiet messages",
		}
	default:
		return QuietCaller{}, &QuietMessageError{
			status:  http.StatusForbidden,
			code:    "permission_denied",
			message: "this credential cannot post quiet messages",
		}
	}
}

func WriteQuietMessageError(w http.ResponseWriter, qerr *QuietMessageError) {
	if qerr.retryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(qerr.retryAfter))
	}
	body := apierr.CodeBody(w, qerr.status, qerr.code, errors.New(qerr.message))
	if qerr.retryAfter > 0 {
		body["retry_after"] = qerr.retryAfter
	}
	apierr.WriteBody(w, qerr.status, body)
}

func QuietSendNodeReply(res assistantwire.QuietMessageReceipt, qerr *QuietMessageError) assistantwire.QuietSendReply {
	if qerr == nil {
		return assistantwire.QuietSendReply{
			Status:         assistantwire.QuietSendOK,
			Kept:           res.Kept,
			Deduplicated:   res.Deduplicated,
			ConversationID: res.ConversationID,
			QueuedCount:    res.QueuedCount,
			ExpiresAt:      res.ExpiresAt,
		}
	}
	status := assistantwire.QuietSendUnavailable
	switch qerr.status {
	case http.StatusBadRequest:
		status = assistantwire.QuietSendInvalid
	case http.StatusForbidden, http.StatusNotFound, http.StatusConflict, http.StatusTooManyRequests:
		status = assistantwire.QuietSendFailed
	}
	return assistantwire.QuietSendReply{
		Status:     status,
		Code:       qerr.code,
		Reason:     qerr.message,
		RetryAfter: qerr.retryAfter,
	}
}

func (c QuietCaller) RateKey() string { return c.rateKey }

func (c QuietCaller) DefaultFrom() string { return c.defaultFrom }

func (c QuietCaller) DefaultTitle() string { return c.defaultTitle }

func (c QuietCaller) Scoped() bool { return c.scoped }

func (c QuietCaller) IsExtension() bool { return c.isExtension }

func NewQuietMessageError(status int, code, message string, retryAfter int) *QuietMessageError {
	return &QuietMessageError{status: status, code: code, message: message, retryAfter: retryAfter}
}

func NodeQuietCaller(rateKey, from string) QuietCaller {
	return QuietCaller{rateKey: rateKey, defaultFrom: from, defaultTitle: "External"}
}
