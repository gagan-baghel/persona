package commandgate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// Fingerprint compares the complete canonical input value, not a parsed
// command or a route. Object key order and formatting are not identity: a
// PostgreSQL JSONB round trip may change both. The command and every other value
// still must match, so a changed call stays behind a fresh card.
func Fingerprint(ix proto.Interaction) (string, error) {
	input, err := canonicalDetachedInput(ix.ToolInput)
	if err != nil {
		return "", err
	}
	return FingerprintWithInput(ix, input)
}

// LegacyFingerprint is the original on-disk grant representation. Its raw
// JSON bytes remain accepted so an upgrade cannot strand an already approved
// one-time continuation. New grants use Fingerprint above.
func LegacyFingerprint(ix proto.Interaction) (string, error) {
	return FingerprintWithInput(ix, ix.ToolInput)
}

// FingerprintWithInput builds a call fingerprint with the provided input bytes.
func FingerprintWithInput(ix proto.Interaction, input json.RawMessage) (string, error) {
	b, err := json.Marshal(struct {
		Machine string          `json:"machine"`
		Session string          `json:"session"`
		Cwd     string          `json:"cwd"`
		Kind    string          `json:"kind"`
		Tool    string          `json:"tool"`
		Input   json.RawMessage `json:"input"`
	}{ix.MachineID, ix.SessionID, ix.ExecutionCwd, ix.Kind, ix.ToolName, input})
	return string(b), err
}

// canonicalStoredDetachedFingerprint upgrades the original raw-JSON envelope without
// trusting malformed, trailing or unknown data. The destination, tool and call
// kind remain exact; only the input value is canonicalized.
func canonicalStoredDetachedFingerprint(raw string) (string, error) {
	var envelope struct {
		Machine string          `json:"machine"`
		Session string          `json:"session"`
		Cwd     string          `json:"cwd"`
		Kind    string          `json:"kind"`
		Tool    string          `json:"tool"`
		Input   json.RawMessage `json:"input"`
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(&envelope); err != nil {
		return "", err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			err = errors.New("multiple fingerprint values")
		}
		return "", err
	}
	input, err := canonicalDetachedInput(envelope.Input)
	if err != nil {
		return "", err
	}
	return FingerprintWithInput(proto.Interaction{MachineID: envelope.Machine, SessionID: envelope.Session,
		ExecutionCwd: envelope.Cwd, Kind: envelope.Kind, ToolName: envelope.Tool}, input)
}

// FingerprintMatches compares a stored grant with a canonical call fingerprint.
func FingerprintMatches(stored, canonical string) bool {
	if stored == canonical {
		return true
	}
	upgraded, err := canonicalStoredDetachedFingerprint(stored)
	return err == nil && upgraded == canonical
}

// StoredFingerprintDigest computes the journal digest for a current or legacy grant.
func StoredFingerprintDigest(fingerprint string) (string, bool) {
	canonical, err := canonicalStoredDetachedFingerprint(fingerprint)
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:]), true
}

func canonicalDetachedInput(raw json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		// A journal tombstone intentionally omits the executable call. Treat its
		// absent input as JSON null so two identical tombstones can be finalized;
		// live detachable requests still require non-empty input at ingress.
		return json.RawMessage("null"), nil
	}
	canonical, err := proto.CanonicalJSON(raw)
	if err != nil {
		return nil, fmt.Errorf("canonicalize the exact tool input: %w", err)
	}
	return canonical, nil
}

// FingerprintDigest binds a journal without persisting the command or
// other tool arguments that the fingerprint contains.
func FingerprintDigest(ix proto.Interaction) (string, error) {
	fingerprint, err := Fingerprint(ix)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(fingerprint))
	return hex.EncodeToString(sum[:]), nil
}
