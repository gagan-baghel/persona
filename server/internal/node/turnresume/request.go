package turnresume

import (
	"context"
	"encoding/json"
	"errors"
)

type ctxKey struct{}

// Request is the manager's fenced resume instruction. Fields are unexported:
// this application package exposes behaviour through accessors, never records.
type Request struct {
	ownerID     string
	after       string
	checkpoint  int64
	ownerHash   []byte
	claimToken  string
	model       string
	effort      string
	configDir   string
	fingerprint string
}

type wireRequest struct {
	OwnerID     string `json:"owner_client_msg_id"`
	After       string `json:"answer_again_after"`
	Checkpoint  int64  `json:"checkpoint_seq"`
	OwnerHash   []byte `json:"owner_text_hash"`
	ClaimToken  string `json:"claim_token"`
	Model       string `json:"model"`
	Effort      string `json:"effort"`
	ConfigDir   string `json:"config_dir"`
	Fingerprint string `json:"model_fingerprint"`
}

func (r *Request) decode(raw []byte) error {
	var w wireRequest
	if err := json.Unmarshal(raw, &w); err != nil {
		return err
	}
	r.ownerID, r.after, r.checkpoint, r.ownerHash, r.claimToken = w.OwnerID, w.After, w.Checkpoint, w.OwnerHash, w.ClaimToken
	r.model, r.effort, r.configDir, r.fingerprint = w.Model, w.Effort, w.ConfigDir, w.Fingerprint
	return nil
}

func (r *Request) OwnerID() string    { return r.ownerID }
func (r *Request) After() string      { return r.after }
func (r *Request) Checkpoint() int64  { return r.checkpoint }
func (r *Request) OwnerHash() []byte  { return r.ownerHash }
func (r *Request) ClaimToken() string { return r.claimToken }

// With stores the request on ctx.
func With(ctx context.Context, r *Request) context.Context {
	return context.WithValue(ctx, ctxKey{}, r)
}

// From returns the fenced request, or nil.
func From(ctx context.Context) *Request {
	r, _ := ctx.Value(ctxKey{}).(*Request)
	return r
}

// Valid reports whether the fence carries the required identity.
func (r *Request) Valid() bool {
	return r != nil && r.ownerID != "" && r.after != "" && r.claimToken != "" && r.checkpoint > 0
}

// Decode parses and validates the manager's fenced resume RPC params.
func Decode(raw json.RawMessage, sessionID, newSessionID string) (*Request, error) {
	var r Request
	if err := r.decode(raw); err != nil || sessionID == "" || newSessionID != "" || !r.Valid() {
		return nil, errors.New("invalid fenced turn resume")
	}
	return &r, nil
}
