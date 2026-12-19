package larkauth

import (
	"context"

	"github.com/nwverse/persona/server/internal/larksyncwire"
)

func (u *UserAuth) DeviceBegin(ctx context.Context, app larksyncwire.App, scopes []string) (larksyncwire.DeviceChallenge, error) {
	challenge, err := u.client(app).DeviceBegin(ctx, scopes)
	return larksyncwire.DeviceChallenge(challenge), wireError(err)
}

func (u *UserAuth) DevicePoll(ctx context.Context, app larksyncwire.App, deviceCode string) (larksyncwire.DevicePoll, error) {
	poll, err := u.client(app).DevicePoll(ctx, deviceCode)
	return larksyncwire.DevicePoll{Status: string(poll.Status), Token: wireToken(poll.Token), ErrorText: poll.ErrorText}, wireError(err)
}
