package mail

import (
	"context"
	"errors"

	"github.com/emersion/go-imap/v2"
)

// ErrGoogleRevoked is Google's token endpoint refusing the refresh token (invalid_grant): the user revoked the
// grant, changed the password, or it lapsed.
var ErrGoogleRevoked = errors.New("Google authorization expired or was revoked: sign in with Google again")

// LoginRefused reports whether err, from connecting and logging in, means the account's credentials no longer work
// (wrong password, revoked OAuth grant) rather than a passing failure (timeout, refused connection, DNS, the server
// busy, the caller giving up). Only the former is the user's to fix and marks the account as broken.
func LoginRefused(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || unreachable(err) {
		return false
	}
	if errors.Is(err, ErrGoogleRevoked) || errors.Is(err, ErrGmailUnauthorized) {
		return true
	}
	if IsUserError(err) {
		// loginRejected's NO about the credentials or the account, microsoftError's lapsed or refused grant.
		return true
	}
	var ie *imap.Error
	if errors.As(err, &ie) {
		// XOAUTH2 answered NO; UNAVAILABLE is the server being busy.
		return ie.Type == imap.StatusResponseTypeNo && ie.Code != imap.ResponseCodeUnavailable
	}
	return false
}

// MaxLoginErrLen bounds the reason kept for a broken account (runes), so a chatty server cannot fill the settings.
const MaxLoginErrLen = 300

// RecordLogin only changes health on a confirmed rejection or successful login.
func RecordLogin(health map[string]string, id string, err error) bool {
	if err != nil && !LoginRefused(err) {
		return false
	}
	before, had := health[id]
	if err == nil {
		delete(health, id)
		return had
	}
	msg := []rune(err.Error())
	if len(msg) > MaxLoginErrLen {
		msg = append(msg[:MaxLoginErrLen-1], '…')
	}
	health[id] = string(msg)
	return !had || before != string(msg)
}
