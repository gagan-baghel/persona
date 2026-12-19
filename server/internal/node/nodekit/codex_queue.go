package nodekit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var codexHomeTags sync.Map // home string -> 12-char sha256 hex prefix

// CodexHomeTag returns the memoized 12-character hex SHA-256 prefix for a Codex home directory path.
func CodexHomeTag(home string) string {
	if tag, ok := codexHomeTags.Load(home); ok {
		return tag.(string)
	}
	h := sha256.Sum256([]byte(home))
	tag := hex.EncodeToString(h[:6])
	codexHomeTags.Store(home, tag)
	return tag
}

// ParseCodexSourceObject parses a Codex session_meta / state DB subagent JSON source object.
func ParseCodexSourceObject(raw json.RawMessage) (parent string, guardian, sub bool) {
	var top struct {
		Subagent json.RawMessage `json:"subagent"`
	}
	if json.Unmarshal(raw, &top) != nil || len(top.Subagent) == 0 || bytes.Equal(top.Subagent, []byte("null")) {
		return "", false, false
	}
	var spawn struct {
		ThreadSpawn struct {
			Parent string `json:"parent_thread_id"`
		} `json:"thread_spawn"`
		Other string `json:"other"`
	}
	if top.Subagent[0] == '{' && json.Unmarshal(top.Subagent, &spawn) == nil {
		parent, guardian = spawn.ThreadSpawn.Parent, spawn.Other == "guardian"
	}
	return parent, guardian, true
}

// PickLatestCodexQueueDB returns the highest-numbered queue_<N>.sqlite path inside home from directory entry names.
func PickLatestCodexQueueDB(home string, names []string) string {
	db, version := "", -1
	for _, name := range names {
		if !strings.HasPrefix(name, "queue_") || !strings.HasSuffix(name, ".sqlite") {
			continue
		}
		v, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "queue_"), ".sqlite"))
		if err == nil && v > version {
			db, version = filepath.Join(home, name), v
		}
	}
	return db
}

type codexNativeQueueRow struct {
	Thread  string `json:"thread_id"`
	Payload string `json:"payload_json"`
}

func decodeCodexNativeQueueRows(rows []codexNativeQueueRow) map[string][]string {
	out := map[string][]string{}
	for _, row := range rows {
		var payload struct {
			UserInput *struct {
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
					Path string `json:"path"`
				} `json:"content"`
			} `json:"UserInput"`
		}
		if json.Unmarshal([]byte(row.Payload), &payload) != nil || payload.UserInput == nil {
			continue
		}
		var parts []string
		for _, input := range payload.UserInput.Content {
			switch input.Type {
			case "text":
				parts = append(parts, input.Text)
			case "localImage":
				parts = append(parts, "<attached_images>\n"+input.Path+"\n</attached_images>")
			}
		}
		out[row.Thread] = append(out[row.Thread], strings.Join(parts, "\n\n"))
	}
	return out
}

// CloneCodexNativeQueue returns a deep copy of a per-thread queued prompt map.
func CloneCodexNativeQueue(in map[string][]string) map[string][]string {
	if in == nil {
		return nil
	}
	out := make(map[string][]string, len(in))
	for k, v := range in {
		out[k] = append([]string(nil), v...)
	}
	return out
}

type codexNativeQueueEntry struct {
	sync.Mutex
	at    time.Time
	stamp string
	rows  map[string][]string
	err   error
}

// CodexNativeQueueCache caches decoded queue_*.sqlite rows per Codex home validated by file stamp.
type CodexNativeQueueCache struct {
	mu     sync.Mutex
	byHome map[string]*codexNativeQueueEntry
}

// NewCodexNativeQueueCache constructs an empty native queue cache.
func NewCodexNativeQueueCache() *CodexNativeQueueCache {
	return &CodexNativeQueueCache{byHome: map[string]*codexNativeQueueEntry{}}
}

// Delete removes cached state for home.
func (c *CodexNativeQueueCache) Delete(home string) {
	c.mu.Lock()
	delete(c.byHome, home)
	c.mu.Unlock()
}

// Read returns cached queued items for home when stamp is unchanged, or invokes query to populate a slice of queue rows.
func (c *CodexNativeQueueCache) Read(home, stamp string, retryTTL time.Duration, query func(into any) error) (map[string][]string, error) {
	c.mu.Lock()
	e := c.byHome[home]
	if e == nil {
		e = &codexNativeQueueEntry{}
		c.byHome[home] = e
	}
	c.mu.Unlock()

	e.Lock()
	defer e.Unlock()

	if stamp == e.stamp && (e.err == nil || time.Since(e.at) < retryTTL) {
		return CloneCodexNativeQueue(e.rows), e.err
	}

	e.at, e.stamp = time.Now(), stamp
	var rows []codexNativeQueueRow
	err := query(&rows)
	e.err = err
	if err != nil {
		e.rows = nil
		return nil, err
	}
	out := decodeCodexNativeQueueRows(rows)
	e.rows = out
	return CloneCodexNativeQueue(out), nil
}
