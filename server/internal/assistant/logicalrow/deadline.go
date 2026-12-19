package logicalrow

import "time"

// InputDeadlineDefault is how long a logical input attempt may wait for its receipt before it
// expires. The root Service keeps the mutable test/env override of this value; this package
// owns the accepted bounds and the override parser.
const InputDeadlineDefault = 150 * time.Second

// InputDeadlineMin and InputDeadlineMax bound the PERSONA_INPUT_DELIVERY_DEADLINE override.
const (
	InputDeadlineMin = 30 * time.Second
	InputDeadlineMax = 30 * time.Minute
)

// ParseInputDeadline parses the delivery-deadline override; ok=false keeps the default.
// Values outside the supported window are rejected rather than silently shortening or
// extending the receipt wait.
func ParseInputDeadline(v string) (time.Duration, bool) {
	d, err := time.ParseDuration(v)
	if err != nil || d < InputDeadlineMin || d > InputDeadlineMax {
		return 0, false
	}
	return d, true
}
