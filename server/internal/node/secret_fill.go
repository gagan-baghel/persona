package node

import (
	"bytes"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/node/computerport"
	"github.com/nwverse/persona/server/internal/proto"
)

// fillStage is where the node's fill callers take staged fill values: the process's hand-offs (Node.handoffs), as
// secret.stage keeps them; a test may give its own. The Cua driver fill path (computer_fill.go) uses it directly; the
// computer-use browser module reaches the same stage through the computerport fill-taker seam registered below.
var fillStage = func() *secretStage {
	processStageOnce.Do(func() { processStage = newSecretStage() })
	return processStage
}

func init() {
	computerport.ProvideFillTaker(func(ticket string) [][]byte {
		return fillStage().takeFill(ticket)
	})
}

// This file keeps the secret.stage {fill} half of the process secret stage in the node core: the browser and the Cua
// driver fill paths both stage values here (secretenv.go), and only the matching program's call takes them. The
// browser-side fill automation lives in the computer-use module (internal/modules/computer-use/nodebrowser), which
// reads the ticket through the narrow computerport fill-taker seam rather than importing the node root.

// stageFill keeps a browser call's values sealed to stage key p.KeyID, for a ticket only takeFill takes. They are
// hidden in that call's browser results and its conversation's later ones (the module's fill memory), not in
// everything the process sends: a short value (a one-time code, a user name) would garble ordinary output.
func (s *secretStage) stageFill(p proto.SecretStageParams, now time.Time) (any, error) {
	s.mu.Lock()
	k, ok := s.keys[p.KeyID]
	delete(s.keys, p.KeyID) // one use, opened or not
	s.mu.Unlock()
	if !ok || now.After(k.expires) {
		return nil, errors.New("secret.stage: the key is unknown, used or expired: ask for a new one")
	}
	values, err := proto.OpenSecretFill(k.priv, p.KeyID, p.Sealed)
	clear(p.Sealed)
	if err != nil {
		return nil, errors.New("secret.stage: " + err.Error())
	}
	if err := checkFillValues(values); err != nil {
		clearValues(values)
		return nil, err
	}
	ticket, err := randomHex(32)
	if err != nil {
		clearValues(values)
		return nil, err
	}
	expires := now.Add(proto.SecretStageKeep)
	s.mu.Lock()
	s.dropExpired(now)
	if len(s.staged) >= secretStageMost {
		s.mu.Unlock()
		clearValues(values)
		return nil, errors.New("secret.stage: too many hand-offs at once")
	}
	s.staged[ticket] = stagedSecrets{fill: true, values: values, expires: expires}
	s.mu.Unlock()
	time.AfterFunc(proto.SecretStageKeep, func() { s.take(ticket, false) }) // not used in time: gone
	return proto.SecretStageResult{Ticket: ticket, ExpiresAt: expires.UTC()}, nil
}

// takeFill removes a browser call's values staged under ticket and returns them (the caller zeroes them); nil when it
// is unknown, used, expired or an Agent start's (which stays for its start).
func (s *secretStage) takeFill(ticket string) [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.staged[ticket]
	if !ok || !st.fill {
		return nil
	}
	delete(s.staged, ticket)
	if time.Now().After(st.expires) {
		clearValues(st.values)
		return nil
	}
	return st.values
}

func checkFillValues(values [][]byte) error {
	if len(values) == 0 || len(values) > proto.SecretFillMost {
		return fmt.Errorf("secret.stage: 1 to %d values", proto.SecretFillMost)
	}
	for i, v := range values {
		if len(v) == 0 || len(v) > proto.SecretFillValueMost || bytes.IndexByte(v, 0) >= 0 || !utf8.Valid(v) {
			return fmt.Errorf("secret.stage: value %d: text of 1 byte to 16 KB without NUL", i+1)
		}
	}
	return nil
}

func clearValues(values [][]byte) {
	for _, v := range values {
		clear(v)
	}
}
