package assistantwire

// CloudCodeKeepalive is a separate opt-in: old Claude permissions never enable it.
type CloudCodeKeepalive struct {
	Enabled             bool `json:"enabled"`
	FastIntervalMinutes int  `json:"fast_interval_minutes,omitempty"`
	IntervalMinutes     int  `json:"interval_minutes,omitempty"`
	MinContextTokens    int  `json:"min_context_tokens,omitempty"`
}

func (p CloudCodeKeepalive) Valid() bool {
	return p.FastIntervalMinutes >= 0 && p.FastIntervalMinutes <= 55 && p.IntervalMinutes >= 0 && p.IntervalMinutes <= 55 && p.MinContextTokens >= 0 && p.MinContextTokens <= 10000000
}

func NewCacheKeepalive(enabled *bool, minutes, max *int, cloud CloudCodeKeepalive) CacheKeepalive {
	p := CacheKeepalive{Enabled: enabled != nil && *enabled, IntervalMinutes: 55, MaxRequests: 24, CloudCode: cloud}
	if minutes != nil {
		p.IntervalMinutes = *minutes
	}
	if max != nil {
		p.MaxRequests = *max
	}
	if p.IntervalMinutes < 1 || p.IntervalMinutes > 55 || p.MaxRequests < 1 || p.MaxRequests > 144 {
		p.IntervalMinutes, p.MaxRequests = 55, 24
	}
	return p
}
