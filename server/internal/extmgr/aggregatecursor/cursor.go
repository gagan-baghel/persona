package aggregatecursor

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const (
	cursorVersion       = 1
	maxCursorTokenBytes = 24 << 10
	maxCursorSources    = 64
	cursorSigningKey    = "persona/aggregate-cursor/signing/v1"
	cursorTokenPrefix   = "v1"
)

var (
	errCursorInvalid = errors.New("invalid aggregate cursor")
	errCursorExpired = errors.New("expired aggregate cursor")
)

type cursorSource struct {
	Source   assistantwire.AggregateCursorSourceID `json:"source"`
	Revision assistantwire.AggregateCursorRevision `json:"revision,omitempty"`
}

type cursorPayload struct {
	Version   int            `json:"version"`
	IssuedAt  int64          `json:"issued_at"`
	ExpiresAt int64          `json:"expires_at"`
	Index     int            `json:"index,omitempty"`
	Sources   []cursorSource `json:"sources"`
}

// CursorCodec authenticates opaque cursor positions. Its derived signing key never leaves the process. A codec is safe
// for concurrent use.
type CursorCodec struct {
	signingKey [sha256.Size]byte
	ttl        time.Duration
}

// NewCursorCodec derives a domain-separated authentication key. TTL must be positive and key must contain at least 32
// bytes; neither error includes key material.
func NewCursorCodec(key []byte, ttl time.Duration) (*CursorCodec, error) {
	if len(key) < 32 {
		return nil, errors.New("aggregate cursor key must contain at least 32 bytes")
	}
	if ttl <= 0 {
		return nil, errors.New("aggregate cursor TTL must be positive")
	}
	return &CursorCodec{signingKey: deriveCursorKey(key, cursorSigningKey), ttl: ttl}, nil
}

func deriveCursorKey(key []byte, label string) [sha256.Size]byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(label))
	var derived [sha256.Size]byte
	copy(derived[:], mac.Sum(nil))
	return derived
}

func (c *CursorCodec) encode(payload cursorPayload) (assistantwire.AggregateCursorToken, error) {
	plain, err := json.Marshal(payload)
	if err != nil {
		return "", errCursorInvalid
	}
	signature := cursorMAC(c.signingKey, plain)
	token := cursorTokenPrefix + "." + base64.RawURLEncoding.EncodeToString(plain) + "." +
		base64.RawURLEncoding.EncodeToString(signature)
	if len(token) > maxCursorTokenBytes {
		return "", errors.New("aggregate cursor exceeds its encoded size limit")
	}
	return assistantwire.AggregateCursorToken(token), nil
}

func (c *CursorCodec) open(token assistantwire.AggregateCursorToken, now time.Time) (cursorPayload, error) {
	if len(token) == 0 || len(token) > maxCursorTokenBytes {
		return cursorPayload{}, errCursorInvalid
	}
	parts := strings.Split(string(token), ".")
	if len(parts) != 3 || parts[0] != cursorTokenPrefix {
		return cursorPayload{}, errCursorInvalid
	}
	plain, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(plain) == 0 {
		return cursorPayload{}, errCursorInvalid
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(signature) != sha256.Size || !hmac.Equal(signature, cursorMAC(c.signingKey, plain)) {
		return cursorPayload{}, errCursorInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(plain))
	decoder.DisallowUnknownFields()
	var payload cursorPayload
	if err := decoder.Decode(&payload); err != nil {
		return cursorPayload{}, errCursorInvalid
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return cursorPayload{}, errCursorInvalid
	}
	if payload.Version != cursorVersion || payload.IssuedAt <= 0 || payload.ExpiresAt <= payload.IssuedAt {
		return cursorPayload{}, errCursorInvalid
	}
	if now.Unix() >= payload.ExpiresAt {
		return cursorPayload{}, errCursorExpired
	}
	if len(payload.Sources) > maxCursorSources || payload.Index < 0 || payload.Index > len(payload.Sources) {
		return cursorPayload{}, errCursorInvalid
	}
	seen := make(map[assistantwire.AggregateCursorSourceID]bool, len(payload.Sources))
	for _, source := range payload.Sources {
		if !validSourceID(source.Source) || seen[source.Source] ||
			(source.Revision != "" && !validRevision(source.Revision)) {
			return cursorPayload{}, errCursorInvalid
		}
		seen[source.Source] = true
	}
	return payload, nil
}

func cursorMAC(key [sha256.Size]byte, plain []byte) []byte {
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write([]byte(cursorTokenPrefix))
	_, _ = mac.Write(plain)
	return mac.Sum(nil)
}
