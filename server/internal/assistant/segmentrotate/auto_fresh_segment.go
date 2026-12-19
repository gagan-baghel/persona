package segmentrotate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// ErrAutoFreshSegmentPatch refuses a malformed automatic chat section settings update.
var ErrAutoFreshSegmentPatch = errors.New("invalid automatic chat section settings")

// DecodeAutoFreshSegmentPatch reads and validates one automatic chat section settings patch.
func DecodeAutoFreshSegmentPatch(raw json.RawMessage) (assistantwire.AutoFreshSegmentPatch, error) {
	var p assistantwire.AutoFreshSegmentPatch
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return p, fmt.Errorf("%w: %v", ErrAutoFreshSegmentPatch, err)
	}
	if p == (assistantwire.AutoFreshSegmentPatch{}) {
		return p, ErrAutoFreshSegmentPatch
	}
	return p, nil
}

// FreshSegmentValues projects a resolved section rotation policy to the client view.
func FreshSegmentValues(p Policy) assistantwire.AutoFreshSegmentValues {
	return assistantwire.AutoFreshSegmentValues{
		Enabled: p.Enabled(), IdleMinutes: p.IdleMinutes(), MinCompactions: p.MinCompactions(),
		MaxItems: p.MaxItems(), MaxTokens: p.MaxTokens(),
	}
}

// FreshSegmentSettings projects a resolved section rotation policy with its bounds to the client settings view.
func FreshSegmentSettings(p Policy) *assistantwire.AutoFreshSegmentSettings {
	return &assistantwire.AutoFreshSegmentSettings{
		AutoFreshSegmentValues: FreshSegmentValues(p),
		IdleMinutesDefault:     DefaultIdleMinutes, IdleMinutesMax: MaxIdleMinutes, IdleMinutesMin: MinIdleMinutes,
		MinCompactionsDefault: DefaultMinCompactions, MinCompactionsMax: MaxMinCompactions,
		MaxItemsDefault: DefaultMaxItems, MaxItemsMax: MaxItemsLimit,
		MaxTokensDefault: DefaultMaxTokens, MaxTokensMax: MaxTokensLimit,
	}
}
