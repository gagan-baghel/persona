package voice

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// What the avatar service last declared, kept across the extension's restarts (docs/assistant/voice.md 5.13
// "Controls"). The expressions and looks an upstream session is told and declares tools with (Plugin.avatarExpressions,
// Plugin.avatarLooks) are learnt from an avatar session's start answer, which a call's first upstream session nearly
// always starts before; kept only in memory, every restart (a deploy) would leave its first call's first session
// without them. So the extension keeps them in its own data directory (PERSONA_EXTENSION_DATA, which the host makes
// for every extension under its registered extensions/ directory), by avatar service, and reads them as it starts:
// that first session has them at once, and nothing waits for the avatar service for it. A later session's declaration
// replaces them (one that declares none removes them); what a call sends is still checked against its own avatar
// session's declaration (avatar_controls.go).

// avatarKeptFile is the file in the extension's data directory that keeps them.
const avatarKeptFile = "avatar_controls.json"

// avatarKeptVersion is the file's format; a file of another is not read (and is replaced by the next write).
const avatarKeptVersion = 1

// avatarKeptMost bounds the avatar services kept: the oldest goes first.
const avatarKeptMost = 8

// avatarKept is the file: by avatar service (avatarServiceKey), what it last declared.
type avatarKept struct {
	Version  int                           `json:"version"`
	Services map[string]avatarKeptDeclared `json:"services"`
}

// avatarKeptDeclared is what one avatar service last declared: its expressions, its looks (only when more than one),
// and when it was written.
type avatarKeptDeclared struct {
	Expressions []string  `json:"expressions,omitempty"`
	Looks       []string  `json:"looks,omitempty"`
	At          time.Time `json:"at"`
}

// avatarServiceKey names the configured avatar service and character in the file: a digest of its dialect, address
// and avatar id, so another service or character is never told the names of this one, and the file holds no address.
func avatarServiceKey(e AvatarEndpoint) string {
	sum := sha256.Sum256([]byte(e.dialect + "\n" + e.url + "\n" + e.avatarID))
	return hex.EncodeToString(sum[:8])
}

// avatarKeptPath is the file's path ("" when the extension has no data directory, or no avatar: nothing is kept).
func (pl *Plugin) avatarKeptPath() string {
	if pl.cfg.DataDir == "" || !pl.cfg.HasAvatar() {
		return ""
	}
	return filepath.Join(pl.cfg.DataDir, avatarKeptFile)
}

// readAvatarKept reads the file at path: none (and no error) when it is not there or is of another version.
func readAvatarKept(path string) (avatarKept, error) {
	var k avatarKept
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return avatarKept{}, nil
	}
	if err != nil {
		return avatarKept{}, pathless(err)
	}
	if err := json.Unmarshal(b, &k); err != nil {
		return avatarKept{}, err
	}
	if k.Version != avatarKeptVersion {
		return avatarKept{}, nil
	}
	return k, nil
}

// pathless is err without the path it names: the log says what went wrong, not where the data directory is.
func pathless(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err
	}
	return err
}

// loadAvatarKept takes what the configured avatar service last declared, as the extension starts (New): the
// expressions and looks the upstream sessions are told and declare tools with until an avatar session of this run
// declares its own. Names that are not names are left out, as in a declaration.
func (pl *Plugin) loadAvatarKept() {
	path := pl.avatarKeptPath()
	if path == "" {
		return
	}
	k, err := readAvatarKept(path)
	if err != nil {
		pl.logf("avatar: the controls kept from before could not be read (%v): learnt from the first avatar session", err)
		return
	}
	d, ok := k.Services[avatarServiceKey(pl.cfg.Avatar())]
	if !ok {
		return
	}
	in := avatarControls{}
	for _, n := range d.Expressions {
		if avatarExpressionName.MatchString(n) && !slices.Contains(in.expressions, n) && len(in.expressions) < avatarCtlNamesMost {
			in.expressions = append(in.expressions, n)
		}
	}
	for _, v := range d.Looks {
		if avatarVariantID.MatchString(v) && !slices.Contains(in.looks, v) && len(in.looks) < avatarCtlNamesMost {
			in.looks = append(in.looks, v)
		}
	}
	pl.knowAvatarControls(in)
	pl.kept.Lock()
	pl.keptNow = avatarKeptDeclared{Expressions: pl.knownExpressions(), Looks: pl.knownLooks()}
	pl.kept.Unlock()
	pl.logf("avatar: controls kept from before: %d expressions, %d looks", len(pl.knownExpressions()), len(pl.knownLooks()))
}

// knowAvatarControls makes k's looks (when more than one) and expressions (when any) the ones the upstream sessions
// that start from now on are told and declare tools with.
func (pl *Plugin) knowAvatarControls(k avatarControls) {
	if k.switchable() {
		looks := slices.Clone(k.looks)
		pl.avatarLooks.Store(&looks)
	} else {
		pl.avatarLooks.Store(nil)
	}
	if len(k.expressions) > 0 {
		names := slices.Clone(k.expressions)
		pl.avatarExpressions.Store(&names)
	} else {
		pl.avatarExpressions.Store(nil)
	}
}

// keepAvatarControls writes what the upstream sessions now go by (knownExpressions, knownLooks) for the configured
// avatar service, when it is not what the file has already, in the background: an avatar session's declaration is
// taken with the call's lock held, and the file is not that call's business. One write at a time, each of what is
// known as it goes, so the last write is of the last declaration. A service that declared none is removed.
func (pl *Plugin) keepAvatarControls() {
	path := pl.avatarKeptPath()
	if path == "" {
		return
	}
	go func() {
		pl.kept.Lock()
		defer pl.kept.Unlock()
		now := avatarKeptDeclared{Expressions: pl.knownExpressions(), Looks: pl.knownLooks()}
		if slices.Equal(now.Expressions, pl.keptNow.Expressions) && slices.Equal(now.Looks, pl.keptNow.Looks) {
			return
		}
		k, err := readAvatarKept(path)
		if err != nil {
			k = avatarKept{} // unreadable: written anew
		}
		k.Version = avatarKeptVersion
		if k.Services == nil {
			k.Services = map[string]avatarKeptDeclared{}
		}
		key := avatarServiceKey(pl.cfg.Avatar())
		if len(now.Expressions) == 0 && len(now.Looks) == 0 {
			delete(k.Services, key)
		} else {
			now.At = time.Now().UTC()
			k.Services[key] = now
			for len(k.Services) > avatarKeptMost {
				oldest := ""
				for s, d := range k.Services {
					if oldest == "" || d.At.Before(k.Services[oldest].At) {
						oldest = s
					}
				}
				delete(k.Services, oldest)
			}
		}
		if err := writeAvatarKept(path, k); err != nil {
			pl.logf("avatar: could not keep the controls for the next start (%v)", err)
			return
		}
		pl.keptNow = now
		if len(now.Expressions) == 0 && len(now.Looks) == 0 {
			pl.logf("avatar: no controls kept for the next start: the service declared none")
			return
		}
		pl.logf("avatar: controls kept for the next start: %d expressions, %d looks", len(now.Expressions), len(now.Looks))
	}()
}

// writeAvatarKept replaces the file at path with k, whole or not at all (a temporary file renamed over it), readable by
// the extension's user only.
func writeAvatarKept(path string, k avatarKept) error {
	b, err := json.Marshal(k)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), avatarKeptFile+".*")
	if err != nil {
		return pathless(err)
	}
	tmp := f.Name()
	_, werr := f.Write(append(b, '\n'))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmp, 0o600)
	}
	if werr == nil {
		werr = os.Rename(tmp, path)
	}
	if werr != nil {
		_ = os.Remove(tmp) // the temporary file of a write that failed, never the kept file
		return pathless(werr)
	}
	return nil
}
