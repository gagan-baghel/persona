// Package reader reads the Messages app's data on a Mac (docs/plans/plan-connectors.md "5. iMessage connector"):
// ~/Library/Messages/chat.db and the address book for names, read-only, through macOS's own /usr/bin/sqlite3
// (personad is built without cgo). It runs in the node of the Mac the hub was told to read (imessage.machine): the
// files are protected by macOS (Full Disk Access), and nothing here writes to them, marks anything read or sends.
//
// Conversations are what the user sees in Messages: a person's chats over iMessage, SMS and RCS are one, a group is
// its own. Their ids are hashes (imessage-<12 hex>): no phone number in an id, a URL or a log line.
//
//persona:layer application
package reader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/extensions/imessage/reader/internal/wire"
)

// ID is the connector ID and the prefix of every conversation ID.
const ID = "imessage"

// Reader reads one home's Messages data.
type Reader struct {
	home, sqlitePath string
	via, executable  string

	mu       sync.Mutex
	contacts *contacts
	loaded   time.Time
}

// New creates a reader for home using sqlitePath (the system sqlite3 when empty).
// The permission guide uses via ("launchd" or "ssh") and the node executable.
func New(home, sqlitePath, via, executable string) *Reader {
	return &Reader{home: home, sqlitePath: sqlitePath, via: via, executable: executable}
}

// The reader exposes its own result types. Only the reader can import the private wire package.
type (
	Status       = wire.Status
	Person       = wire.Person
	Chat         = wire.Chat
	Message      = wire.Message
	Attachment   = wire.Attachment
	ChatsPage    = wire.ChatsPage
	MessagesPage = wire.MessagesPage
	Batch        = wire.Batch
	ChangesPage  = wire.ChangesPage
	Hit          = wire.Hit
)

const (
	StateOK            wire.State = "ok"
	StateNotConfigured wire.State = "not_configured"
	StateNoPermission  wire.State = "no_permission"
	StateError         wire.State = "error"
)

var (
	ErrNoPermission = errors.New("no permission to read the Messages data")
	ErrNoChat       = errors.New("no such conversation")
)

func (r *Reader) chatDB() string { return filepath.Join(r.home, "Library", "Messages", "chat.db") }

func (r *Reader) sqlite() string {
	if r.sqlitePath != "" {
		return r.sqlitePath
	}
	return "/usr/bin/sqlite3"
}

// Status checks that chat.db is there and readable.
func (r *Reader) Status(ctx context.Context) Status {
	st := Status{State: StateOK, Via: r.via}
	if _, err := os.Stat(r.chatDB()); err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return r.denied(st)
		}
		st.State, st.Error = StateNotConfigured, "这台电脑上没有「信息」的数据"
		return st
	}
	var rows []struct{ N int }
	if err := r.query(ctx, r.chatDB(), "SELECT count(*) AS n FROM chat", &rows); err != nil {
		if errors.Is(err, ErrNoPermission) {
			return r.denied(st)
		}
		st.State, st.Error = StateError,
			wire.Failure("读不了「信息」的数据："+err.Error())
	}
	return st
}

func (r *Reader) denied(st Status) Status {
	st.State = StateNoPermission
	st.Error = "macOS 不让 Persona 读这台 Mac 上的「信息」：要给它「完全磁盘访问权限」"
	if r.via == "launchd" {
		exe := r.executable
		if exe == "" {
			exe = "personad"
		}
		st.Guide = []string{
			"在这台 Mac 上打开「系统设置 › 隐私与安全性 › 完全磁盘访问权限」",
			"点「+」，按 ⇧⌘G 输入 " + exe + "，选中它，打开它的开关",
			"回到 Persona 刷新。Persona 更新后如果又读不了，把它的开关关了再打开",
		}
	} else {
		st.Guide = []string{
			"在这台 Mac 上打开「系统设置 › 通用 › 共享」",
			"点「远程登录」右边的 ⓘ，打开「允许远程用户完全访问磁盘」",
			"回到 Persona 刷新。注意：这样经 ssh 登录这台 Mac 的任何会话都能读整个磁盘",
		}
	}
	return st
}

// query runs one SELECT read-only and decodes its rows (sqlite3's -json) into out, a pointer to a slice of structs.
// Every value spliced into SQL is an integer or a checked identifier: nothing from a request reaches it as text.
func (r *Reader) query(ctx context.Context, db, sql string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.sqlite(), "-readonly", "-bail", "-json", "-cmd", ".timeout 3000", db)
	cmd.Stdin = strings.NewReader(sql)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			if errors.Is(ctxErr, context.DeadlineExceeded) {
				return fmt.Errorf("sqlite3 took too long: %w", ctxErr)
			}
			return ctxErr
		}
		msg := strings.ToLower(stderr.String())
		switch {
		case strings.Contains(msg, "authorization denied"), strings.Contains(msg, "not permitted"),
			strings.Contains(msg, "unable to open database"):
			return ErrNoPermission
		}
		// The error names the database's path at most, never a row.
		return fmt.Errorf("sqlite3: %s", firstLine(stderr.String(), err))
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil // no rows: sqlite3 prints nothing
	}
	return json.Unmarshal(raw, out)
}

func firstLine(s string, err error) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if s == "" {
		s = err.Error()
	}
	n := 0
	for i := range s {
		if n == 200 {
			return string([]rune(s[:i]))
		}
		n++
	}
	return s
}

// appleEpoch is 2001-01-01 UTC, where Messages counts its dates from: nanoseconds since macOS 10.13, seconds before.
const appleEpoch = 978307200

func appleTime(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	if v > 1e11 || v < -1e11 {
		return time.Unix(appleEpoch+v/1e9, v%1e9).UTC()
	}
	return time.Unix(appleEpoch+v, 0).UTC()
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func ints(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ",")
}

func isContextErr(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// names are this Mac's contacts, read again every few minutes.
func (r *Reader) names(ctx context.Context) (*contacts, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.contacts != nil && time.Since(r.loaded) < 5*time.Minute {
		return r.contacts, nil
	}
	c, err := r.loadContacts(ctx)
	if err != nil {
		if isContextErr(ctx, err) {
			return nil, err
		}
		c = &contacts{} // no names: numbers are shown instead
	}
	r.contacts, r.loaded = c, time.Now()
	return c, nil
}
