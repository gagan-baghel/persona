package assistant

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/screencard"
	"github.com/nwverse/persona/server/internal/proto"
)

func (s *Service) dialogRefusal(ctx context.Context, c proto.Session, err error) error {
	return screencard.Refusal(ctx, s, c, err)
}
