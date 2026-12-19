package commandgate

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/rpc"
	"golang.org/x/sync/errgroup"
)

// InvalidateNodes wakes connected nodes. Old peers continue using their minute-based policy refresh.
func InvalidateNodes(ctx context.Context, ids []string, send func(context.Context, string) error) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var group errgroup.Group
	group.SetLimit(8)
	for _, id := range ids {
		group.Go(func() error {
			err := send(ctx, id)
			if err == nil || isUnknownAssistantGateMethod(err) {
				return nil
			}
			return fmt.Errorf("invalidate assistant gate cache on %s: %w", id, err)
		})
	}
	return group.Wait()
}

func isUnknownAssistantGateMethod(err error) bool {
	unknownText := func(text string) bool {
		text = strings.TrimSpace(text)
		return text == "unknown method" || text == "unknown method "+assistantwire.MethodAssistantLarkInvalidate
	}
	var re *rpc.Error
	if errors.As(err, &re) && (re.Code == bus.CodeUnknownMethod || unknownText(re.Message)) {
		return true
	}
	return unknownText(err.Error())
}
