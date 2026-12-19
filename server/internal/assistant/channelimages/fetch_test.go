package channelimages

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/remoteimage"
)

func TestChannelImageOnlyFetchesWebAddresses(t *testing.T) {
	get := func(_ context.Context, _, address string, _ int) (*remoteimage.Image, error) {
		t.Fatalf("fetched %q", address)
		return nil, nil
	}
	for _, address := range []string{"/Users/me/chart.png", "file:///etc/passwd", "data:image/png;base64,AAAA"} {
		if _, ok := fetch(t.Context(), "examplechat", address, get, t.Logf); ok {
			t.Errorf("%q was sent", address)
		}
	}
}
