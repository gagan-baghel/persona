package overviewdigest

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Read is the in-process read-only port for surfaces that need the server-owned
// digest without an HTTP self-call. The source is loaded exactly once, scoring and
// ordering stay in Build, and callers receive the same DTO as the HTTP route.
func Read(ctx context.Context, src Source, axis string, limit int) (assistantwire.OverviewDigest, error) {
	in, err := src.OverviewDigestInput(ctx)
	if err != nil {
		return assistantwire.OverviewDigest{}, err
	}
	in.Axis = NormalizeAxis(axis)
	if limit > 0 {
		in.TopNLimit = limit
	}
	if in.Now.IsZero() {
		in.Now = time.Now().UTC()
	} else {
		in.Now = in.Now.UTC()
	}
	return Build(in), nil
}
