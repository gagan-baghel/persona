//go:build !assistant_shard || assistant_channels_ext

package assistant

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// The standing board, the workbench and the companions are the lark module's; these tests of the core drive them
// through the module's layer, which lets a test set the board's clock and timer, hold its lock and look at the notices
// (modules/lark/layer_board.go). They skip without the module, as needsLarkLayer does.

const CompanionNotify = "notify"

// The module's settle and quiet times for the board (modules/lark/board.go); a change there fails the tests below.
const (
	boardSettle = 3 * time.Second
	boardOffFor = time.Minute
)

// workbenchStampMost is the size over which a card is not stamped (modules/lark/workbench_pin.go).
const workbenchStampMost = 22000

// boardRef is the board the chat's state has, nil when it has none.
func (s *Service) boardRef(ctx context.Context) *botBoardRef {
	var ref *botBoardRef
	s.larkModule().Book(ctx, func(b assistantwire.ChatBook) { ref = b.Board() })
	return ref
}

// setBoardRef puts the board in the chat's state.
func (s *Service) setBoardRef(ctx context.Context, ref *botBoardRef) {
	s.larkModule().Book(ctx, func(b assistantwire.ChatBook) { b.SetBoard(ref) })
}

// wbT is a line of the workbench's wording (the catalog the module draws from).
func wbT(l i18n.Lang, key string, args ...i18n.Args) string {
	return i18n.T(l, "assistant-feishu_workbench."+key, args...)
}
