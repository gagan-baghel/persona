package hub

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// Ephemeral short-lived read-only view link tokens (jv_...): minted only for trusted managers over the
// internal bus (extwire.HubViewLinkMint) so owner-only private channel cards (such as Lark DM cards) can
// open conversations in a browser or embedded webview without prompting for sign-in or granting write access.
//
// View link tokens are stored hashed in memory only (never in device_tokens), enforce the same default-deny
// read-only HTTP and WebSocket rules as roleReadOnly, cannot be exchanged via POST /api/v1/auth/tokens for
// a permanent credential, and expire automatically after their TTL.
const (
	viewLinkPrefix    = "jv_"
	tokenKindViewLink = "view_link"

	viewLinkDefaultTTL = 4 * time.Hour
	viewLinkMaxTTL     = 4 * time.Hour
	viewLinkMaxActive  = 1024
)

type viewLinkEntry struct {
	id        string
	createdAt time.Time
	expiresAt time.Time
}

type viewLinkStore struct {
	mu      sync.Mutex
	entries map[string]viewLinkEntry // token hash -> entry
}

type viewLinkMintRequest struct {
	TTLSeconds int `json:"ttl_seconds,omitempty"`
}

type viewLinkMintResponse struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (h *Hub) mintViewLink(ttl time.Duration) (string, time.Time, error) {
	if ttl <= 0 {
		ttl = viewLinkDefaultTTL
	}
	if ttl > viewLinkMaxTTL {
		return "", time.Time{}, errors.New("view link ttl exceeds maximum")
	}
	tok := viewLinkPrefix + randomHex(24)
	hash := hashToken(tok)
	now := time.Now().UTC()
	expiresAt := now.Add(ttl)

	s := &h.viewLinks
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = make(map[string]viewLinkEntry)
	}
	for k, e := range s.entries {
		if !now.Before(e.expiresAt) {
			delete(s.entries, k)
		}
	}
	for len(s.entries) >= viewLinkMaxActive {
		oldestKey := ""
		var oldest time.Time
		for k, e := range s.entries {
			if oldestKey == "" || e.createdAt.Before(oldest) {
				oldestKey, oldest = k, e.createdAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(s.entries, oldestKey)
	}
	s.entries[hash] = viewLinkEntry{
		id:        "view_" + hash[:12],
		createdAt: now,
		expiresAt: expiresAt,
	}
	return tok, expiresAt, nil
}

func (h *Hub) lookupViewLink(tok string) (principal, bool) {
	if tok == "" {
		return principal{}, false
	}
	hash := hashToken(tok)
	now := time.Now().UTC()

	s := &h.viewLinks
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[hash]
	if !ok {
		return principal{}, false
	}
	if !now.Before(e.expiresAt) {
		delete(s.entries, hash)
		return principal{}, false
	}
	return principal{
		ID:        e.id,
		Name:      "Temporary view link",
		Role:      roleReadOnly,
		Kind:      tokenKindViewLink,
		ExpiresAt: e.expiresAt,
	}, true
}

func (h *Hub) hasViewLinkID(id string) bool {
	if id == "" {
		return false
	}
	now := time.Now().UTC()
	s := &h.viewLinks
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, e := range s.entries {
		if e.id == id {
			if !now.Before(e.expiresAt) {
				delete(s.entries, k)
				return false
			}
			return true
		}
	}
	return false
}

func (h *Hub) hubViewLinkMint(_ context.Context, params json.RawMessage) (any, error) {
	var req viewLinkMintRequest
	if len(params) > 0 {
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
	}
	ttl := viewLinkDefaultTTL
	if req.TTLSeconds < 0 {
		return nil, errors.New("ttl_seconds must be non-negative")
	}
	if req.TTLSeconds > 0 {
		ttl = time.Duration(req.TTLSeconds) * time.Second
	}
	tok, expiresAt, err := h.mintViewLink(ttl)
	if err != nil {
		return nil, err
	}
	return viewLinkMintResponse{Token: tok, ExpiresAt: expiresAt}, nil
}
