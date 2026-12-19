package channelroute

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/channel"
)

// Revision hashes the saved routing choices. Translated labels, live status, recent conversations and
// effective routing hints can change independently of channel settings.
func Revision(v channel.View, version uint64, target *channel.Target, mode channel.ThreadMode, idleHours int, features map[string]bool) string {
	if v.ID == channel.Feishu {
		target = v.Target
		features = make(map[string]bool, len(v.Features))
		for _, feature := range v.Features {
			features[feature.ID] = feature.On
		}
	} else if features == nil {
		features = channel.DefaultFeatures
	}
	if target != nil {
		saved := *target
		saved.Title = ""
		target = &saved
	}
	// All fields are JSON primitives and encoding/json sorts the feature map's keys.
	raw, _ := json.Marshal(struct {
		ID              string
		Version         uint64
		Enabled         bool
		Target          *channel.Target
		ThreadMode      channel.ThreadMode
		ThreadIdleHours int
		Features        map[string]bool
	}{v.ID, version, v.Enabled, target, mode, idleHours, features})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
