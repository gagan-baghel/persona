package assistant

import (
	"context"
	"errors"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/callerror"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// meetingProfile keeps unattended starts in the original signed-in Claude profile (#6015).
const meetingProfile = "legacy"

type signedInProfileKey struct{}

// Ordinary starts apply the implicit profile at dispatch. Task and background
// starts keep their original whole-start compatibility path.
func (s *Service) startSignedIn(ctx context.Context, p StartParams) (proto.Session, error) {
	if !p.TaskExecution && p.Origin != OriginTask {
		return s.start(context.WithValue(ctx, signedInProfileKey{}, true), p)
	}
	p.ConfigDir = meetingProfile
	sess, err := s.start(ctx, p)
	if nodeOutdated(err) || profileRefused(err) {
		p.ConfigDir = ""
		return s.start(ctx, p)
	}
	return sess, err
}

func nodeOutdated(err error) bool {
	var re *rpc.Error
	return errors.As(err, &re) && re.Code == proto.CodeNodeOutdated
}

func profileRefused(err error) bool { return callerror.ProfileRefused(err) }

// unknownMethod: a node answered that it does not know the method (an older node).
func unknownMethod(err error) bool {
	return err != nil && strings.Contains(err.Error(), "unknown method")
}
