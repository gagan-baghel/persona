package toolcli

import (
	"fmt"
	"strings"
)

// Tags override the JSON field; --tag "" clears tags after server normalization.
func routineTagArgs(args []string) ([]string, []string, error) {
	if len(args) == 0 || (args[0] != "schedule_routine" && args[0] != "schedule_followup") {
		return args, nil, nil
	}
	out := []string{args[0]}
	var tags []string
	for i := 1; i < len(args); i++ {
		switch {
		case args[i] == "--tag":
			if i+1 == len(args) || strings.HasPrefix(args[i+1], "--") {
				return nil, nil, fmt.Errorf("--tag needs a label (use --tag= for an empty label)")
			}
			i++
			tags = append(tags, args[i])
		case strings.HasPrefix(args[i], "--tag="):
			tags = append(tags, strings.TrimPrefix(args[i], "--tag="))
		default:
			out = append(out, args[i])
		}
	}
	return out, tags, nil
}
