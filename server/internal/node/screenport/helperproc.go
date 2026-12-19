package screenport

// Shared mechanics for starting the signed Persona helper apps (Persona Screen, Persona Input) on a Mac: the signed
// copy directory, the LaunchServices launch, the private 0600 Unix-socket dial with a one-time token, the token-line
// read, the once-per-version ask record and the Phone Screen preflight parse. The node core's Persona Input lifecycle
// and the optional screen-share module's Persona Screen/Phone Screen cluster both use these, so neither side owns a
// copy and the module never imports the node root. The update-backed signer and official-signature probe are wired by
// the node core (which may import the update package); a nil wiring means "no signing setting / not probed".

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/osproc"
)

// HelperSigner is what a copied helper needs of a macOS code-signer.
type HelperSigner interface {
	Sign(ctx context.Context, path string) error
	Meets(ctx context.Context, path string) bool
}

// SignMacHelper builds this Mac's node signing signer for a helper bundle id (nil, nil without a signing setting).
// The node core wires the update-backed factory from its init; the default is unwired so the leaf kit keeps no update
// dependency. Tests replace the variable directly.
var SignMacHelper func(bundleID string) (HelperSigner, error)

// MacHelperSigner invokes the wired signer factory; an unwired factory reads as no signer.
func MacHelperSigner(bundleID string) (HelperSigner, error) {
	if SignMacHelper == nil {
		return nil, nil
	}
	return SignMacHelper(bundleID)
}

// OfficialSigned reports whether an installed helper bundle is already officially signed, so the node need not copy and
// re-sign it. The node core wires the nodeupdate probe; unwired reads as not official.
var OfficialSigned func(ctx context.Context, source string) bool

// IsOfficialSigned invokes the wired official-signature probe.
func IsOfficialSigned(ctx context.Context, source string) bool {
	if OfficialSigned == nil {
		return false
	}
	return OfficialSigned(ctx, source)
}

// HelperCopyDir is where the node keeps its signed copies of the helper apps (~/.persona/bin). A variable for tests.
var HelperCopyDir = func() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(identity.DataDir(home), "bin")
}

// LaunchHelper starts a helper bundle through LaunchServices with args, without bringing it forward. A variable for
// tests.
var LaunchHelper = func(ctx context.Context, helper string, args ...string) error {
	out, err := exec.CommandContext(ctx, "/usr/bin/open", append([]string{"-g", "-n", helper, "--args"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("open: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// HelperDialWait bounds a helper's start: launched, connected and token said. A variable for tests.
var HelperDialWait = 10 * time.Second

// DialHelper starts the helper on a private 0600 Unix socket, with extra arguments after its own, and returns its
// connection once the helper has connected and said the token. The socket file goes as soon as one connection is in.
func DialHelper(ctx context.Context, helper string, extra ...string) (net.Conn, error) {
	dir, err := os.MkdirTemp("", "persona-screen-") // the user's own temporary directory, 0700
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s")
	l, err := osproc.Listen("unix", sock)
	if err != nil {
		return nil, err
	}
	defer l.Close()
	if err := os.Chmod(sock, 0o600); err != nil {
		return nil, err
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	token := hex.EncodeToString(raw[:])
	if err := LaunchHelper(ctx, helper, append([]string{"--socket", sock, "--token", token}, extra...)...); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(HelperDialWait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = l.(*osproc.UnixListener).SetDeadline(deadline)
	c, err := l.Accept()
	if err != nil {
		return nil, fmt.Errorf("the helper did not connect: %w", err)
	}
	_ = c.SetReadDeadline(deadline)
	// The first line is the token. Read a byte at a time: nothing after the line may be taken from the stream.
	got, err := ReadTokenLine(c)
	if err != nil || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
		_ = c.Close()
		if err == nil {
			err = errors.New("wrong token")
		}
		return nil, fmt.Errorf("the helper's first line: %w", err)
	}
	_ = c.SetReadDeadline(time.Time{})
	return c, nil
}

// ReadTokenLine reads the first line unbuffered: a buffered reader would take the stream's first bytes with it.
func ReadTokenLine(r io.Reader) (string, error) {
	var b strings.Builder
	one := make([]byte, 1)
	for b.Len() <= 256 {
		if _, err := io.ReadFull(r, one); err != nil {
			return "", err
		}
		if one[0] == '\n' {
			return b.String(), nil
		}
		b.WriteByte(one[0])
	}
	return "", errors.New("too long")
}

// AskRecord remembers which helper version macOS was already asked about, so the permission prompt happens once per
// version. The record file is kept beside the node's helper copy.
type AskRecord struct {
	mu   sync.Mutex
	file func() string
}

// NewAskRecord builds an ask record backed by file.
func NewAskRecord(file func() string) *AskRecord { return &AskRecord{file: file} }

// Asked says whether macOS was asked for this helper version.
func (a *AskRecord) Asked(stamp string) bool {
	if stamp == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	b, err := os.ReadFile(a.file())
	return err == nil && strings.TrimSpace(string(b)) == stamp
}

// Claim records this helper version as asked, and says whether the caller is the one to ask: false when it was asked
// already, or when the record can't be written (no asking that can't be remembered).
func (a *AskRecord) Claim(stamp string) bool {
	if stamp == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	f := a.file()
	if b, err := os.ReadFile(f); err == nil && strings.TrimSpace(string(b)) == stamp {
		return false
	}
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		return false
	}
	return os.WriteFile(f, []byte(stamp+"\n"), 0o600) == nil
}

// ParsePhoneScreenPreflight reads the helper's `phone_screen: <version> granted|missing` line: version 0 when the
// helper has no Phone Screen (one from before it prints no such line).
func ParsePhoneScreenPreflight(out string) (int, string) {
	for _, line := range strings.Split(out, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "phone_screen:")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) != 2 {
			return 0, ""
		}
		v, err := strconv.Atoi(f[0])
		if err != nil || v < 1 || (f[1] != "granted" && f[1] != "missing") {
			return 0, ""
		}
		return v, f[1]
	}
	return 0, ""
}
