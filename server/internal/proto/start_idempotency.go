package proto

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// StartIdempotencyKey identifies one new-Agent start on one computer. Its
// embedded issue time lets a computer reject old keys after pruning receipts.
type StartIdempotencyKey string

const (
	StartIdempotencyKeep        = 48 * time.Hour
	CodeStartIdempotencyExpired = "start_idempotency_expired"
	CodeStartOutcomeUnknown     = "start_outcome_unknown"
)

func NewStartIdempotencyKey(now time.Time) StartIdempotencyKey {
	return StartIdempotencyKey(fmt.Sprintf("%x-%s", now.Unix(), rand.Text()))
}

func (k StartIdempotencyKey) IssuedAt() (time.Time, error) {
	stamp, nonce, ok := strings.Cut(string(k), "-")
	if !ok || len(nonce) != 26 || strings.IndexFunc(nonce, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= '2' && r <= '7')
	}) != -1 {
		return time.Time{}, errors.New("invalid start idempotency key")
	}
	unix, err := strconv.ParseInt(stamp, 16, 64)
	if err != nil || unix <= 0 || strconv.FormatInt(unix, 16) != stamp {
		return time.Time{}, errors.New("invalid start idempotency key timestamp")
	}
	return time.Unix(unix, 0), nil
}

// KeyOfStart reads either spelling of a durable start identity sent to a node.
func KeyOfStart(params any) StartIdempotencyKey {
	var p struct {
		IdempotencyKey StartIdempotencyKey `json:"idempotency_key"`
		OpID           StartIdempotencyKey `json:"op_id"`
	}
	raw, _ := json.Marshal(params)
	_ = json.Unmarshal(raw, &p)
	if p.IdempotencyKey != "" {
		return p.IdempotencyKey
	}
	if _, err := p.OpID.IssuedAt(); err == nil {
		return p.OpID
	}
	return ""
}
