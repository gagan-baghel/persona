package kbhistory

import (
	"context"
	"encoding/json"
	"errors"
)

// Only anonymous source states cross the process boundary. The answer indexes
// this round's approved list. It cannot name a connector, chat, path or cursor.
type sourceState struct {
	State       string `json:"state"`
	Requeue     bool   `json:"requeue,omitempty"`
	ModeChanged bool   `json:"mode_changed,omitempty"`
}

func (s sourceState) due() bool {
	return s.State == "" || s.State == "deferred" && (s.Requeue || s.ModeChanged)
}

func prepare(states []sourceState) []int {
	order := []int{}
	for i, s := range states {
		if s.due() {
			order = append(order, i)
		}
	}
	return order
}

// RunScheduled binds a round to one verified installation. Standalone
// embedders use the same policy directly through RunOnce.
func (s *Driver) RunScheduled(ctx context.Context, data string, call func(context.Context, json.RawMessage, *[]int) error) error {
	d := s.newRun(data)
	d.prepare = call
	return d.runOnce(ctx)
}

func (d *historyDriver) schedule(ctx context.Context, states []sourceState) ([]int, error) {
	if d.prepare == nil {
		return prepare(states), nil
	}
	data, err := json.Marshal(states)
	if err != nil {
		return nil, err
	}
	var order []int
	if err := d.prepare(ctx, data, &order); err != nil {
		return nil, err
	}
	seen := make([]bool, len(states))
	for _, i := range order {
		if i < 0 || i >= len(states) || seen[i] || !states[i].due() {
			return nil, errors.New("invalid history source order")
		}
		seen[i] = true
	}
	return order, ctx.Err()
}
