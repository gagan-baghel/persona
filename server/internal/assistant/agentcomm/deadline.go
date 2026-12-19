package agentcomm

import (
	"errors"
	"time"
)

// ValidDeadline limits a new communication grant to the next 24 hours.
func ValidDeadline(deadline, now time.Time) error {
	if !deadline.After(now) || deadline.After(now.Add(24*time.Hour)) {
		return errors.New("communication deadline must be in the next 24 hours")
	}
	return nil
}
