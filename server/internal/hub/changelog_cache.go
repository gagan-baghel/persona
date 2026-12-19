package hub

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/update"
)

const (
	changelogSummaryTimeout = 10 * time.Second
	changelogRetryAfter     = 2 * time.Minute
	changelogWorkers        = 3
	changelogRetryKeys      = 64
)

type changelogSummaryCache struct {
	mu      sync.Mutex
	running map[string]bool
	retry   map[string]time.Time
}

func changelogSummaryPath(dir, since, head string, lang i18n.Lang) string {
	key := sha256.Sum256([]byte(strings.Join([]string{"1", since, head, string(lang)}, "\x00")))
	return filepath.Join(dir, "cache", "changelog", hex.EncodeToString(key[:])+".json")
}

// lookup never waits for a model. The running entry reserves the cache key until the atomic write completes.
func (c *changelogSummaryCache) lookup(path string, changes int, start bool, ctx context.Context,
	summarize func(context.Context) (assistantwire.ChangelogSummaryDraft, error)) (assistantwire.ChangelogSummaryDraft, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var draft assistantwire.ChangelogSummaryDraft
	if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() && st.Size() <= 64<<10 {
		if _, err := update.Load(path, &draft); err == nil && validChangelogDraft(draft, changes) {
			return draft, false
		}
	}
	if c.running[path] {
		return assistantwire.ChangelogSummaryDraft{}, true
	}
	if !start || ctx == nil || ctx.Err() != nil || len(c.running) >= changelogWorkers || time.Now().Before(c.retry[path]) {
		return assistantwire.ChangelogSummaryDraft{}, false
	}
	if c.running == nil {
		c.running = make(map[string]bool)
	}
	c.running[path] = true
	go c.generate(ctx, path, changes, summarize)
	return assistantwire.ChangelogSummaryDraft{}, true
}

func (c *changelogSummaryCache) generate(ctx context.Context, path string, changes int, summarize func(context.Context) (assistantwire.ChangelogSummaryDraft, error)) {
	ctx, cancel := context.WithTimeout(ctx, changelogSummaryTimeout)
	defer cancel()
	draft, err := summarize(ctx)
	saved := err == nil && ctx.Err() == nil && validChangelogDraft(draft, changes) && update.Save(path, draft) == nil

	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.running, path)
	if saved {
		delete(c.retry, path)
		return
	}
	if c.retry == nil {
		c.retry = make(map[string]time.Time)
	}
	if len(c.retry) >= changelogRetryKeys {
		var oldest string
		for candidate, until := range c.retry {
			if oldest == "" || until.Before(c.retry[oldest]) {
				oldest = candidate
			}
		}
		delete(c.retry, oldest)
	}
	c.retry[path] = time.Now().Add(changelogRetryAfter)
}

func validChangelogDraft(draft assistantwire.ChangelogSummaryDraft, changes int) bool {
	minHighlights := 1
	if changes >= 5 {
		minHighlights = 5
	}
	if n := len(draft.Highlights); n < minHighlights || n > min(8, changes) {
		return false
	}
	titles := make(map[string]bool, len(draft.Highlights))
	for _, h := range draft.Highlights {
		title, description := strings.TrimSpace(h.Title), strings.TrimSpace(h.Description)
		folded := strings.ToLower(title)
		if title == "" || description == "" || titles[folded] || utf8.RuneCountInString(title) > 100 ||
			utf8.RuneCountInString(description) > 320 || strings.ContainsAny(title+description, "\r\n\x00") {
			return false
		}
		titles[folded] = true
	}
	return true
}
