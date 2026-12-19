package assistant

import "github.com/nwverse/persona/server/internal/assistant/convpins"

const leaderOrderMax = convpins.LeaderOrderMax

func normalizeLeaderOrder(in []string) ([]string, error) {
	return convpins.NormalizeLeaderOrder(in, validSessionID)
}
