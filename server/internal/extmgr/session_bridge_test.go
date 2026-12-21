package extmgr

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/extensions/recording/sessionport"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/meetingsession/meetingsessionapp"
	"github.com/nwverse/persona/server/internal/meetingsessionwire"
)

type sessionBridgeHarness struct {
	t      *testing.T
	bridge *sessionBridge
	svc    *meetingsessionapp.Service
	port   *meetingsessionapp.PortAdapter
	path   string
	token  string
}

func newSessionBridgeHarness(t *testing.T) *sessionBridgeHarness {
	t.Helper()
	svc := meetingsessionapp.NewService(nil)
	adapter := meetingsessionapp.NewPortAdapter(svc, nil)
	path := filepath.Join(t.TempDir(), "session.sock")
	b, err := startSessionBridge(path, adapter, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	_, token := b.issue("recording")
	return &sessionBridgeHarness{t: t, bridge: b, svc: svc, port: adapter, path: path, token: token}
}

func (h *sessionBridgeHarness) client(t *testing.T, token string) *sessionport.Client {
	t.Helper()
	c, err := sessionport.NewClient(h.path, token)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestSessionBridgeAllMethodsReachResidentService(t *testing.T) {
	h := newSessionBridgeHarness(t)
	c := h.client(t, h.token)
	ctx := context.Background()
	machine, session, domain := "machine-1", "session-turn", "recording-1"

	sentAt, err := c.SessionTurnSent(ctx, machine, session, domain, false)
	if err != nil || sentAt.IsZero() {
		t.Fatalf("TurnSent = %v, %v", sentAt, err)
	}
	if running, err := c.SessionTurnRunning(ctx, machine, session); err != nil || !running {
		t.Fatalf("TurnRunning = %v, %v", running, err)
	}
	if running, err := c.SessionTurnAgentRunning(ctx, machine); err != nil || !running {
		t.Fatalf("TurnAgentRunning = %v, %v", running, err)
	}
	c.SessionTurnUnsent(machine, session, sentAt)
	if running, err := c.SessionTurnRunning(ctx, machine, session); err != nil || running {
		t.Fatalf("TurnRunning after Unsent = %v, %v", running, err)
	}

	sentAt, err = c.SessionTurnSent(ctx, machine, session, domain, true)
	if err != nil {
		t.Fatal(err)
	}
	if !h.svc.TurnStarted(machine, session, false) {
		t.Fatal("direct TurnStarted did not begin the marked turn")
	}
	stopped := c.SessionTurnStopped(machine, session, sentAt.Add(time.Second), "done", false)
	if !stopped {
		t.Fatal("TurnStopped did not end the open turn")
	}
	if running, err := c.SessionTurnRunning(ctx, machine, session); err != nil || running {
		t.Fatalf("TurnRunning after Stop = %v, %v", running, err)
	}

	rollback := c.SessionJustMeMark(machine, "session-justme")
	if !h.svc.JustMeNow(machine, "session-justme") {
		t.Fatal("JustMeMark did not reach the resident book")
	}
	rollback()
	if h.svc.JustMeNow(machine, "session-justme") {
		t.Fatal("JustMe rollback did not restore the book")
	}
	rollback() // idempotent on the client too
	if got := len(h.bridge.marks); got != 0 {
		t.Fatalf("outstanding marks = %d, want 0", got)
	}

	if err := c.GuestSetRoom(ctx, machine, "room-1", domain, "read", "write"); err != nil {
		t.Fatalf("GuestSetRoom: %v", err)
	}
	if tools, guest, err := c.GuestOf(ctx, machine, "room-1"); err != nil || !guest || len(tools) != 2 {
		t.Fatalf("GuestOf = %v, %v, %v", tools, guest, err)
	}
	if room, found, err := c.RoomOf(ctx, machine, "room-1"); err != nil || !found || room != domain {
		t.Fatalf("RoomOf = %q, %v, %v", room, found, err)
	}
	if !c.IsRoom("room-1") {
		t.Fatal("IsRoom = false after GuestSetRoom")
	}
	if err := c.GuestDrop(ctx, "room-1"); err != nil {
		t.Fatalf("GuestDrop: %v", err)
	}
	if _, guest, err := c.GuestOf(ctx, machine, "room-1"); err != nil || guest {
		t.Fatalf("GuestOf after Drop: guest=%v err=%v", guest, err)
	}
	if c.IsRoom("room-1") {
		t.Fatal("IsRoom stayed true after GuestDrop")
	}
}

func TestSessionBridgeAuthRotationAndRevocation(t *testing.T) {
	h := newSessionBridgeHarness(t)
	ctx := context.Background()

	for _, token := range []string{"", "wrong-token"} {
		status := sessionBridgeRawCall(t, h.path, token, "/session/room/is", []byte(`{"session":"s"}`))
		if status != http.StatusUnauthorized {
			t.Fatalf("raw status with token %q = %d, want 401", token, status)
		}
	}

	oldClient := h.client(t, h.token)
	newPath, newToken := h.bridge.issue("recording")
	if newPath != h.path || newToken == "" || newToken == h.token {
		t.Fatalf("rotation returned path %q token len %d", newPath, len(newToken))
	}
	if _, err := oldClient.SessionTurnRunning(ctx, "m", "s"); err == nil || sessionport.AsError(err) == nil ||
		!sessionport.AsError(err).Unauthorized() {
		t.Fatalf("old token after rotation err = %v, want unauthorized", err)
	}
	newClient := h.client(t, newToken)
	if _, err := newClient.SessionTurnRunning(ctx, "m", "s"); err != nil {
		t.Fatalf("new token: %v", err)
	}

	// A mark made by the old generation is removed when its grant rotates.
	_ = newClient.SessionJustMeMark("m", "mark-session")
	if got := len(h.bridge.marks); got != 1 {
		t.Fatalf("marks before revoke = %d, want 1", got)
	}
	h.bridge.revokeExtension("recording")
	if got := len(h.bridge.marks); got != 0 {
		t.Fatalf("marks after revoke = %d, want 0", got)
	}
	if _, err := newClient.SessionTurnRunning(ctx, "m", "s"); err == nil ||
		!sessionport.AsError(err).Unauthorized() {
		t.Fatalf("revoked token err = %v, want unauthorized", err)
	}
}

func TestSessionBridgeAllowlistAndRunObserver(t *testing.T) {
	h := newSessionBridgeHarness(t)
	m := &Manager{sessionBridge: h.bridge}

	other := host.Spec{}
	m.bindSessionBridge("other", &other)
	if other.StartEnv != nil || other.Observe != nil {
		t.Fatal("non-recording extension received a session grant")
	}

	approved := host.Spec{}
	m.bindSessionBridge("recording", &approved)
	if approved.StartEnv == nil || approved.Observe == nil {
		t.Fatal("recording run was not bound")
	}
	env := approved.StartEnv()
	var socket, token string
	for _, entry := range env {
		if len(entry) > len(sessionBridgeSocketEnv)+1 && entry[:len(sessionBridgeSocketEnv)+1] == sessionBridgeSocketEnv+"=" {
			socket = entry[len(sessionBridgeSocketEnv)+1:]
		}
		if len(entry) > len(sessionBridgeTokenEnv)+1 && entry[:len(sessionBridgeTokenEnv)+1] == sessionBridgeTokenEnv+"=" {
			token = entry[len(sessionBridgeTokenEnv)+1:]
		}
	}
	if socket != h.path || token == "" {
		t.Fatalf("injected socket=%q token empty=%v", socket, token == "")
	}
	approved.Observe.Run(host.RunExit, "exit")
	client := h.client(t, token)
	if _, err := client.SessionTurnRunning(context.Background(), "m", "s"); err == nil ||
		!sessionport.AsError(err).Unauthorized() {
		t.Fatalf("token after run exit err = %v, want unauthorized", err)
	}
}

func TestSessionBridgeConcurrentUse(t *testing.T) {
	h := newSessionBridgeHarness(t)
	c := h.client(t, h.token)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			machine := "machine"
			session := "room"
			if err := c.GuestSetRoom(ctx, machine, session, "rec", "read"); err != nil {
				t.Errorf("GuestSetRoom: %v", err)
				return
			}
			if _, _, err := c.GuestOf(ctx, machine, session); err != nil {
				t.Errorf("GuestOf: %v", err)
			}
			_ = c.IsRoom(session)
		}(i)
	}
	wg.Wait()
}

func TestMeetingSessionHotPathStaysInProcessAfterBridgeClose(t *testing.T) {
	h := newSessionBridgeHarness(t)
	h.bridge.Close()

	ctx := context.Background()
	svc := h.svc
	if _, err := svc.TurnSent(ctx, "m", "s", "rec", true); err != nil {
		t.Fatal(err)
	}
	if running, err := svc.TurnRunning(ctx, "m", "s"); err != nil || !running {
		t.Fatalf("direct TurnRunning = %v, %v", running, err)
	}
	rollback := svc.JustMeMark("m", "just")
	if !svc.JustMeNow("m", "just") {
		t.Fatal("direct JustMeNow missed the mark")
	}
	rollback()
	if err := svc.PutGuest(ctx, "room", meetingsessionwire.GuestRecord{
		MachineID: "m", Kind: meetingsessionwire.GuestKindMeeting, DomainID: "rec",
	}); err != nil {
		t.Fatal(err)
	}
	if tools, guest, err := svc.GuestOf(ctx, "m", "room"); err != nil || !guest || tools != nil {
		t.Fatalf("direct GuestOf = %v, %v, %v", tools, guest, err)
	}
	if room, ok, err := svc.RoomOf(ctx, "m", "room"); err != nil || !ok || room != "rec" {
		t.Fatalf("direct RoomOf = %q, %v, %v", room, ok, err)
	}
	if !svc.IsRoom("room") {
		t.Fatal("direct IsRoom = false")
	}
	svc.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{
		DomainID: "rec", Title: "Meeting", State: meetingsessionwire.CaptureStateActive,
	})
	if active := svc.ActiveCaptures(""); len(active) != 1 || active[0].DomainID != "rec" {
		t.Fatalf("direct ActiveCaptures = %+v", active)
	}
}

func sessionBridgeRawCall(t *testing.T, socketPath, token, path string, body []byte) int {
	t.Helper()
	dial := (&net.Dialer{Timeout: 5 * time.Second}).DialContext
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dial(ctx, "unix", socketPath)
	}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"http://persona-session-bridge"+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	return res.StatusCode
}
