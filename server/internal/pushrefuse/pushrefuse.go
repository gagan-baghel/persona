// Package pushrefuse classifies delivery errors for pushes and channel sends: whether the hub gave a final answer,
// or a channel refusal is one sending again would get too. It holds only pure predicates and the two channel-send
// sentinels both sides name, so a feature module can classify without importing the assistant or bus implementation.
//
//persona:layer library
package pushrefuse

import (
	"errors"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// ErrCannotSend: the channel has nowhere to send to yet (a WeChat channel before the owner's first message).
// ErrNoChannel: the channel is not listed now (uninstalled, or between two starts of its extension).
var (
	ErrCannotSend = errors.New("cannot send yet")
	ErrNoChannel  = errors.New("no channel")
)

// codedCarrier is a hub-coded error's code. The assistant's codedError implements it; naming the structural method
// here keeps this leaf independent of the assistant package.
type codedCarrier interface {
	RelayCode() string
}

// Answered recognizes a final hub refusal. Connection failures and timeouts leave delivery uncertain: a stale
// connection (no handshake, or a newer one replaced it) is not an answer.
func Answered(err error) bool {
	var re *rpc.Error
	if errors.As(err, &re) {
		return re.Code != buswire.CodeStaleConnection
	}
	var ce codedCarrier
	return errors.As(err, &ce)
}

// ChannelRefused reports a channel's own coded refusal: a coded error after the hub's tries, which sending it again
// would get too. Not a send that got no answer (no code: a time-out, its program not running), the hub's own (a link
// that dropped, stale_connection) or one the hub asks to be sent again (try_again).
func ChannelRefused(err error) bool {
	var re *rpc.Error
	return errors.As(err, &re) && re.Code != "" &&
		re.Code != buswire.CodeStaleConnection && re.Code != assistantwire.CodeTryAgain
}

// PushRefused reports a channel push that will be refused again if sent again: nowhere to send it, no channel, or the
// channel's own refusal.
func PushRefused(err error) bool {
	return errors.Is(err, ErrCannotSend) || errors.Is(err, ErrNoChannel) || ChannelRefused(err)
}
