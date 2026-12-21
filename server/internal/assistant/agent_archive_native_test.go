//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// nativeNode plays a node's session.archive / session.unarchive: what it answers (nil error: done), and what it got.
type nativeNode struct {
	mu     sync.Mutex
	answer func(method string) (any, error)
	got    []string
}

func playNativeNode(ft *fleetTest, machine string) *nativeNode {
	nn := &nativeNode{}
	ft.d.mu.Lock()
	ft.d.machines[machine].call = func(method string, params json.RawMessage) (any, error) {
		if method != deviceSessionArchive && method != deviceSessionUnarchive {
			return map[string]any{}, nil
		}
		var p struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(params, &p)
		nn.mu.Lock()
		nn.got = append(nn.got, method+" "+p.SessionID)
		answer := nn.answer
		nn.mu.Unlock()
		if answer != nil {
			return answer(method)
		}
		return map[string]any{"native": "done", "via": "app_server"}, nil
	}
	ft.d.mu.Unlock()
	return nn
}

func (nn *nativeNode) calls() []string {
	nn.mu.Lock()
	defer nn.mu.Unlock()
	return append([]string(nil), nn.got...)
}

func (nn *nativeNode) set(answer func(method string) (any, error)) {
	nn.mu.Lock()
	nn.answer = answer
	nn.mu.Unlock()
}

func (s *Service) loadNativeArchives(c context.Context) error { return s.nativeArchives().LoadBook(c) }

func archiveNative(t *testing.T, s *Service, sid string, archived bool) *proto.NativeArchive {
	t.Helper()
	w := archiveRequest(s, "mac", sid, roleFull, archived)
	if w.Code != 200 {
		t.Fatalf("archive %v: %d %s", archived, w.Code, w.Body)
	}
	var body struct {
		OK     bool                 `json:"ok"`
		Native *proto.NativeArchive `json:"native"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || !body.OK {
		t.Fatalf("answer %s: %v", w.Body, err)
	}
	return body.Native
}

func archivedRow(t *testing.T, s *Service, sid string) (proto.Session, bool) {
	t.Helper()
	for _, row := range archiveRows(t, s) {
		if row.SessionID == sid {
			return row, true
		}
	}
	return proto.Session{}, false
}

// Archiving a Codex session archives it in Codex too; once Codex has it archived, the node no longer lists it, and
// Persona keeps showing it as archived and restorable. Restoring it restores it in Codex.
func TestNativeArchiveFollowsPersonaArchive(t *testing.T) {
	ft, rows := archiveTestService(t)
	nn := playNativeNode(ft, "mac")
	if got := archiveNative(t, ft.s, "codex-session", true); got == nil || got.State != nativeArchiveDone || !got.Archived {
		t.Fatalf("native: %+v", got)
	}
	if c := nn.calls(); len(c) != 1 || c[0] != "session.archive codex-session" {
		t.Fatalf("node calls: %v", c)
	}
	ft.sessions("mac", rows[0]) // archived in Codex: gone from the node's list
	row, ok := archivedRow(t, ft.s, "codex-session")
	if !ok || !row.Archived || row.NativeArchive == nil || row.NativeArchive.State != nativeArchiveDone {
		t.Fatalf("archived row: %+v %v", row, ok)
	}
	nn.set(func(string) (any, error) { return map[string]any{"native": "done", "already": true}, nil })
	if got := archiveNative(t, ft.s, "codex-session", false); got == nil || got.State != nativeArchiveDone || got.Archived {
		t.Fatalf("restore: %+v", got)
	}
	if c := nn.calls(); len(c) != 2 || c[1] != "session.unarchive codex-session" {
		t.Fatalf("node calls: %v", c)
	}
	if _, ok := archivedRow(t, ft.s, "codex-session"); ok {
		t.Fatal("restored row still archived")
	}
	// Persona's records survive a restart, the tool's with them.
	restarted, _ := archiveTestService(t)
	restarted.s.setStore(func() Store { return ft.st })
	if err := restarted.s.loadNativeArchives(t.Context()); err != nil {
		t.Fatal(err)
	}
	if v := restarted.s.nativeArchiveView("mac", "codex-session"); v == nil || v.Archived || v.State != nativeArchiveDone {
		t.Fatalf("after a restart: %+v", v)
	}
}

func nativeArchiveList(ft *fleetTest, rows ...proto.Session) {
	ft.d.setSessions("mac", slices.Clone(rows))
	ft.s.nativeArchivesListed("mac")
	synctest.Wait()
}

func TestNativeArchiveIdentityConflictWaitsForSourceChange(t *testing.T) {
	for method, archived := range map[string]bool{deviceSessionArchive: true, deviceSessionUnarchive: false} {
		t.Run(method, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ft, rows := archiveTestService(t)
				rows[1].SourceKind = "identity_conflict"
				nativeArchiveList(ft, rows...)
				sid := rows[1].SessionID
				nn := playNativeNode(ft, "mac")
				refusal := &rpc.Error{Code: "identity_conflict", Message: "ambiguous session"}
				nn.set(func(string) (any, error) { return nil, refusal })
				got := archiveNative(t, ft.s, sid, archived)
				for range 3 {
					<-time.After(45 * time.Minute)
					nativeArchiveList(ft, rows...)
				}
				if calls := nn.calls(); len(calls) != 1 || calls[0] != method+" "+sid {
					t.Fatalf("repeated ambiguous archive calls: %v", calls)
				}
				if got == nil || got.State != nativeArchiveUnsupported || got.Error != refusal.Message || got.Archived != archived {
					t.Fatalf("refusal receipt: %+v", got)
				}
				if archived {
					if row, ok := archivedRow(t, ft.s, sid); !ok || row.NativeArchive == nil || *row.NativeArchive != *got {
						t.Fatalf("archived row: %+v", row.NativeArchive)
					}
				}

				// Reload the same setting into a new manager. A reconnect, an absent row, and new activity
				// on a row still marked ambiguous convey no resolution of the identity conflict.
				restarted, _ := archiveTestService(t)
				restarted.s.setStore(func() Store { return ft.st })
				if err := restarted.s.loadNativeArchives(t.Context()); err != nil {
					t.Fatal(err)
				}
				nn = playNativeNode(restarted, "mac")
				nn.set(func(string) (any, error) { return nil, refusal })
				nativeArchiveList(restarted, rows[0])
				restarted.d.mu.Lock()
				restarted.d.machines["mac"].connected = time.Now()
				restarted.d.mu.Unlock()
				rows[1].UpdatedAt = time.Now()
				nativeArchiveList(restarted, rows...)
				if calls := nn.calls(); len(calls) != 0 {
					t.Fatalf("unresolved conflict retried: %v", calls)
				}

				// Only the source changed on this list. The resulting RPC keeps the original direction.
				nn.set(nil)
				rows[1].SourceKind = "codex_history"
				nativeArchiveList(restarted, rows...)
				<-time.After(45 * time.Minute)
				nativeArchiveList(restarted, rows...)
				if calls := nn.calls(); len(calls) != 1 || calls[0] != method+" "+sid {
					t.Fatalf("resolved conflict calls: %v", calls)
				}
				if got := restarted.s.nativeArchiveView("mac", sid); got == nil || got.State != nativeArchiveDone || got.Archived != archived {
					t.Fatalf("resolved conflict: %+v", got)
				}
			})
		})
	}
}

func TestNativeArchiveNewWishCanRetryIdentityConflict(t *testing.T) {
	ft, rows := archiveTestService(t)
	rows[1].SourceKind = "identity_conflict"
	ft.d.setSessions("mac", rows)
	nn := playNativeNode(ft, "mac")
	nn.set(func(string) (any, error) {
		return nil, &rpc.Error{Code: "identity_conflict", Message: "ambiguous session"}
	})
	sid := rows[1].SessionID
	archiveNative(t, ft.s, sid, true)
	nn.set(nil)
	if got := archiveNative(t, ft.s, sid, true); got == nil || got.State != nativeArchiveDone || !got.Archived {
		t.Fatalf("second wish: %+v", got)
	}
	if calls := nn.calls(); len(calls) != 2 || calls[1] != deviceSessionArchive+" "+sid {
		t.Fatalf("second wish calls: %v", calls)
	}
}

func TestNativeArchiveInFlightRefusalDoesNotReplaceNewWish(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ft, rows := archiveTestService(t)
		row := rows[1]
		nn := playNativeNode(ft, "mac")
		started, release := make(chan struct{}), make(chan struct{})
		nn.set(func(method string) (any, error) {
			if method == deviceSessionArchive {
				close(started)
				<-release
				return nil, &rpc.Error{Code: "identity_conflict", Message: "ambiguous session"}
			}
			return map[string]any{"native": "done", "already": true}, nil
		})
		ft.s.nativeArchiveWanted(row, true)
		<-started
		ft.s.nativeArchiveWanted(row, false)
		close(release)
		synctest.Wait()
		if got := ft.s.nativeArchiveView("mac", row.SessionID); got == nil || got.State != nativeArchiveDone || got.Archived {
			t.Fatalf("newer unarchive wish: %+v", got)
		}
		if calls := nn.calls(); !slices.Equal(calls, []string{deviceSessionArchive + " " + row.SessionID, deviceSessionUnarchive + " " + row.SessionID}) {
			t.Fatalf("archive wishes: %v", calls)
		}
	})
}

func TestNativeArchiveLegacyPendingLearnsPermanentRefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ft, rows := archiveTestService(t)
		sid := rows[1].SessionID
		legacy := map[string]json.RawMessage{
			runtimeListID("mac", sid): json.RawMessage(`{"machine_id":"mac","session_id":"codex-session","archived":true,"state":"pending","error":"ambiguous session","at":"1999-12-31T00:00:00Z","tries":12}`),
		}
		if err := ft.st.PutSetting(t.Context(), ft.s.nativeArchives().RecordsSettingKey(), legacy); err != nil {
			t.Fatal(err)
		}
		if err := ft.s.loadNativeArchives(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := ft.s.nativeArchiveView("mac", sid); got == nil || got.State != nativeArchivePending || !got.Archived {
			t.Fatalf("legacy pending record: %+v", got)
		}
		nn := playNativeNode(ft, "mac")
		nn.set(func(string) (any, error) {
			return nil, &rpc.Error{Code: "identity_conflict", Message: "ambiguous session"}
		})
		// The last published row can predate conflict detection. It cannot by itself clear the refusal.
		rows[1].SourceKind = "codex_history"
		nativeArchiveList(ft, rows...)
		<-time.After(45 * time.Minute)
		nativeArchiveList(ft, rows...)
		if calls := nn.calls(); len(calls) != 1 || calls[0] != deviceSessionArchive+" "+sid {
			t.Fatalf("legacy pending record retried an unchanged source: %v", calls)
		}
	})
}

func TestNativeArchivePermanentRefusalsWaitForChange(t *testing.T) {
	for _, code := range []string{codeSessionNotFound, proto.CodeResumeUnknown, "unsupported", "bad_request", ""} {
		name := code
		if name == "" {
			name = "invalid session id"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ft, rows := archiveTestService(t)
				sid := rows[1].SessionID
				nn := playNativeNode(ft, "mac")
				refusal := &rpc.Error{Code: code, Message: name}
				if code == "" {
					refusal.Message = fmt.Sprintf("invalid session id %q", sid)
				}
				nn.set(func(string) (any, error) { return nil, refusal })
				got := archiveNative(t, ft.s, sid, false)
				<-time.After(45 * time.Minute)
				nativeArchiveList(ft, rows...)
				if calls := nn.calls(); len(calls) != 1 {
					t.Fatalf("permanent refusal retried: %v", calls)
				}
				if got == nil || got.State != nativeArchiveUnsupported || got.Error != refusal.Message {
					t.Fatalf("permanent refusal: %+v", got)
				}
				nn.set(nil)
				rows[1].UpdatedAt = time.Now()
				nativeArchiveList(ft, rows...)
				if code == codeSessionNotFound || code == proto.CodeResumeUnknown {
					if got := ft.s.nativeArchiveView("mac", sid); got == nil || got.State != nativeArchiveDone || got.Archived {
						t.Fatalf("session available again: %+v", got)
					}
				} else if calls := nn.calls(); len(calls) != 1 {
					t.Fatalf("an invalid request or missing capability retried: %v", calls)
				}
			})
		})
	}
}

func TestNativeUnarchiveMissingTargetReappears(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ft, rows := archiveTestService(t)
		nn := playNativeNode(ft, "mac")
		sid := rows[1].SessionID
		archiveNative(t, ft.s, sid, true)
		nativeArchiveList(ft, rows[0])
		nn.set(func(string) (any, error) {
			return nil, &rpc.Error{Code: codeSessionNotFound, Message: "session missing"}
		})
		if got := archiveNative(t, ft.s, sid, false); got == nil || got.State != nativeArchiveUnsupported || got.Archived {
			t.Fatalf("missing target: %+v", got)
		}
		<-time.After(45 * time.Minute)
		nativeArchiveList(ft, rows[0])
		if calls := nn.calls(); len(calls) != 2 {
			t.Fatalf("missing target retried: %v", calls)
		}
		nn.set(nil)
		nativeArchiveList(ft, rows...)
		if got := ft.s.nativeArchiveView("mac", sid); got == nil || got.State != nativeArchiveDone || got.Archived {
			t.Fatalf("returning target: %+v", got)
		}
	})
}

func TestNativeArchivePendingIsRetried(t *testing.T) {
	for _, failure := range []error{
		errors.New("machine offline"), context.DeadlineExceeded, rpc.ErrClosed,
		&rpc.Error{Code: "runtime_away", Message: "runtime disconnected"},
		&rpc.Error{Code: "native_archive_busy", Message: "agent working"},
		&rpc.Error{Code: "native_archive_live", Message: "terminal open"},
		&rpc.Error{Code: "native_archive_failed", Message: "archive failed"},
		&rpc.Error{Code: "unexpected", Message: "unclassified failure"},
	} {
		t.Run(failure.Error(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ft, rows := archiveTestService(t)
				nn := playNativeNode(ft, "mac")
				nn.set(func(string) (any, error) { return nil, failure })
				sid := rows[1].SessionID
				if got := archiveNative(t, ft.s, sid, true); got == nil || got.State != nativeArchivePending || got.Error == "" {
					t.Fatalf("pending: %+v", got)
				}
				for i, delay := range []time.Duration{1, 2, 4, 8, 16, 30, 30} {
					<-time.After(delay*time.Minute - time.Second)
					nativeArchiveList(ft, rows...)
					if calls := nn.calls(); len(calls) != i+1 {
						t.Fatalf("retried before %dm: %v", delay, calls)
					}
					<-time.After(time.Second)
					nativeArchiveList(ft, rows...)
					if calls := nn.calls(); len(calls) != i+2 {
						t.Fatalf("no retry after %dm: %v", delay, calls)
					}
				}
				nn.set(nil)
				<-time.After(30 * time.Minute)
				nativeArchiveList(ft, rows...)
				if got := ft.s.nativeArchiveView("mac", sid); got == nil || got.State != nativeArchiveDone || !got.Archived {
					t.Fatalf("after recovery: %+v", got)
				}
			})
		})
	}
}

func TestNativeArchivePersonaRefusesBusySession(t *testing.T) {
	ft, rows := archiveTestService(t)
	nn := playNativeNode(ft, "mac")
	rows[0].Status = proto.StatusWorking
	ft.d.setSessions("mac", rows)
	if w := archiveRequest(ft.s, "mac", "claude-session", roleFull, true); w.Code != 409 || len(nn.calls()) != 0 {
		t.Fatalf("busy: %d, calls %v", w.Code, nn.calls())
	}
}

// A tool with no archive of its own (Claude Code), and a node older than native archive: Persona's archive alone.
func TestNativeArchiveUnsupported(t *testing.T) {
	ft, _ := archiveTestService(t)
	nn := playNativeNode(ft, "mac")
	nn.set(func(string) (any, error) {
		return map[string]any{"native": "unsupported", "reason": "claude has no archive of its own"}, nil
	})
	if got := archiveNative(t, ft.s, "claude-session", true); got == nil || got.State != nativeArchiveUnsupported {
		t.Fatalf("claude: %+v", got)
	}
	nn.set(func(method string) (any, error) { return nil, &rpc.Error{Message: "unknown method " + method} })
	if got := archiveNative(t, ft.s, "codex-session", true); got == nil || got.State != nativeArchiveUnsupported {
		t.Fatalf("old node: %+v", got)
	}
	if row, ok := archivedRow(t, ft.s, "codex-session"); !ok || !row.Archived {
		t.Fatalf("Persona's archive: %+v", row)
	}
}

// New activity restores a session in Persona by itself (agent_archives.go); the tool is asked to restore it too.
func TestNativeArchiveFollowsAutomaticRestore(t *testing.T) {
	ft, rows := archiveTestService(t)
	nn := playNativeNode(ft, "mac")
	archiveNative(t, ft.s, "codex-session", true)
	rows[1].UpdatedAt = time.Now()
	ft.sessions("mac", rows...)
	ft.s.decorated("mac") // the list as the apps read it: Persona restores it
	ft.sessions("mac", rows...)
	waitUntil(t, func() bool {
		v := ft.s.nativeArchiveView("mac", "codex-session")
		return v != nil && !v.Archived && v.State == nativeArchiveDone
	})
	if c := nn.calls(); len(c) != 2 || c[1] != "session.unarchive codex-session" {
		t.Fatalf("node calls: %v", c)
	}
}

// Archive and close: Codex refuses while the agent's terminal is open; once the close went through, it is asked again
// at once (not after the retry's wait), and archives it.
func TestNativeArchiveAfterArchiveAndClose(t *testing.T) {
	ft, row := closeTestService(t, func(s *proto.Session) { s.Agent = "codex" })
	nn := playNativeNode(ft, "mac")
	nn.set(func(string) (any, error) {
		if len(retiredOf(ft)) == 0 {
			return nil, &rpc.Error{Message: "Codex still has this session open", Code: "native_archive_live"}
		}
		return map[string]any{"native": "done", "via": "cli"}, nil
	})
	res, err := ft.s.archiveAndCloseAgentSession(t.Context(), "mac", row.SessionID)
	if err != nil || !res.Closed {
		t.Fatalf("archive and close: %+v %v", res, err)
	}
	waitUntil(t, func() bool {
		v := ft.s.nativeArchiveView("mac", row.SessionID)
		return v != nil && v.Archived && v.State == nativeArchiveDone
	})
}

func TestNativeArchiveDoneMarksSessionRead(t *testing.T) {
	ft := newFleetTest(t)
	turnAt := time.Now().UTC().Add(-time.Minute)
	ft.d.setSessions("mac", []proto.Session{{MachineID: "mac", SessionID: "codex-native", Agent: "codex", Status: proto.StatusDone, UpdatedAt: turnAt}})
	nn := playNativeNode(ft, "mac")
	nn.set(func(string) (any, error) { return map[string]any{"native": "done", "already": true}, nil })
	key := runtimeListID("mac", "codex-native")
	na := ft.s.nativeArchives()
	na.LoadOnePendingArchive(key, "mac", "codex-native")
	if na.TryOnce(context.Background(), key) {
		t.Fatal("unexpected retry after native done")
	}
	seenTimes, err := ft.st.SeenTimes(context.Background())
	if err != nil || seenTimes[[2]string{"mac", "codex-native"}].Before(turnAt) {
		t.Fatalf("native archive done seen_at = %v (err %v), want >= %v", seenTimes[[2]string{"mac", "codex-native"}], err, turnAt)
	}
}
