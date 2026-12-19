package visualevidence

import (
	"context"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/botcard"
)

// ShotState reports the fields the classifier needs for one screenshot by index.
type ShotState func(i int) (imgKey, path, uploadError string)

// ShotReader performs the bounded root/type/size read of one unresolved screenshot by index and
// returns the stable rejection code ("" on success), exactly like the root Service reader.
type ShotReader func(ctx context.Context, i int) (code string, err error)

// ShotErrorWriter stores the returned code on the screenshot.
type ShotErrorWriter func(i int, code string)

// ClassifyUnresolved runs the same bounded, read-only root/type/size checks the upload path uses
// on screenshots that have no outcome yet (no img_key and no UploadError), writing the deterministic
// rejection code onto them through writeError. It never uploads or mutates bytes itself; the root
// owns the struct, privacy gate and reader. The privacy/isolation gate is the caller's
// responsibility (the root applies it before calling).
func ClassifyUnresolved(ctx context.Context, count int, state ShotState, read ShotReader,
	writeError ShotErrorWriter, perImageTimeout, totalTimeout time.Duration) bool {
	if count == 0 {
		return false
	}
	probeCtx, cancel := context.WithTimeout(ctx, totalTimeout)
	defer cancel()
	changed := false
	for i := 0; i < count && i < MaxScreenshots; i++ {
		imgKey, path, uploadError := state(i)
		if botcard.ValidImageKey(strings.TrimSpace(imgKey)) || strings.TrimSpace(path) == "" ||
			strings.TrimSpace(uploadError) != "" {
			continue
		}
		imgCtx, imgCancel := context.WithTimeout(probeCtx, perImageTimeout)
		code, err := read(imgCtx, i)
		imgCancel()
		if err != nil && code != "" {
			writeError(i, code)
			changed = true
		}
	}
	return changed
}
