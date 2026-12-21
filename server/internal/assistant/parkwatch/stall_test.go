package parkwatch

import "testing"

func TestValidateStallTiming(t *testing.T) {
	for _, v := range []int{0, -1, 60, StallBoundMax} {
		if err := ValidateStallTiming(v, v); err != nil {
			t.Errorf("value %d rejected: %v", v, err)
		}
	}
	for _, v := range []int{-2, 59, StallBoundMax + 1} {
		if err := ValidateStallTiming(v, 0); err == nil {
			t.Errorf("value %d accepted", v)
		}
	}
}
