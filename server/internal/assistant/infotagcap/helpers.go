package infotagcap

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/prompts"
)

// Cache keeps tagging answers and the per-conversation failure book together in the existing
// assistant infoTags field, rather than adding another Service field.
type Cache struct {
	book Book
	mu   sync.Mutex
	m    map[string][]string
}

// Before reports whether this sid may make another model attempt.
func (c *Cache) Before(sid, fingerprint, key string, now time.Time) bool {
	return c.book.Before(sid, fingerprint, key, now)
}

// BeforeShort admits at most one short-budget send per 30s.
func (c *Cache) BeforeShort(sid, fingerprint, key string, now time.Time) bool {
	return c.book.BeforeShort(sid, fingerprint, key, now)
}

// RecordFailure records a full-budget failed attempt for the exact fingerprint/key.
func (c *Cache) RecordFailure(sid, fingerprint, key, turn string, now time.Time) bool {
	return c.book.RecordFailure(sid, fingerprint, key, turn, now)
}

// RecordShortFailure records a short failure without taking the full-length recovery lease.
func (c *Cache) RecordShortFailure(sid, fingerprint, key, turn string, now time.Time) bool {
	return c.book.RecordShortFailure(sid, fingerprint, key, turn, now)
}

// RecordSuccess clears the streak after a real tagging answer.
func (c *Cache) RecordSuccess(sid string) { c.book.RecordSuccess(sid) }

// Failures returns the current consecutive-failure count for logs.
func (c *Cache) Failures(sid string) int { return c.book.Failures(sid) }

// Get returns a cached category answer.
func (c *Cache) Get(key string) ([]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	value, ok := c.m[key]
	return slices.Clone(value), ok
}

// Put stores one answer, bounding the map at max entries.
func (c *Cache) Put(key string, value []string, max int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil || len(c.m) >= max {
		c.m = map[string][]string{}
	}
	c.m[key] = slices.Clone(value)
}

// TurnText returns what the user said and the reply, clipped to maxRunes.
func TurnText(ask, answer string, maxRunes int) string {
	text := strings.TrimSpace(strings.TrimSpace(ask) + "\n\n" + strings.TrimSpace(answer))
	if utf8.RuneCountInString(text) > maxRunes {
		text = string([]rune(text)[:maxRunes])
	}
	return text
}

// Key keys an answer by the category schema version, model and input.
func Key(version int, parts ...string) string {
	sum := sha1.Sum([]byte(strconv.Itoa(version) + "\x00" + strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// JSONModel is the small JSON-completion surface used by info tagging.
type JSONModel interface {
	JSON(context.Context, string, string, any) error
}

// Normalize keeps known categories once, in sorted order; ok reports an unknown input.
func Normalize(cats, known []string) (out []string, ok bool) {
	ok = true
	for _, cat := range cats {
		cat = strings.TrimSpace(strings.ToLower(cat))
		if !slices.Contains(known, cat) {
			ok = false
			continue
		}
		if !slices.Contains(out, cat) {
			out = append(out, cat)
		}
	}
	slices.Sort(out)
	return out, ok
}

// TagInfoWith asks m for text's categories and keeps only known values.
func TagInfoWith(ctx context.Context, m JSONModel, text string, focus, known []string) ([]string, error) {
	var out struct {
		Categories []string `json:"categories"`
	}
	if err := m.JSON(ctx, prompts.RenderInfoTag(prompts.InfoTag{Focus: focus}), text, &out); err != nil {
		return nil, err
	}
	cats, _ := Normalize(out.Categories, known)
	return cats, nil
}
