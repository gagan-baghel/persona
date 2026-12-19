package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

const (
	defaultTaskExecutionWaitSeconds = 600
	maxTaskExecutionWaitSeconds     = 3600
	taskExecutionWaitPoll           = 2 * time.Second
)

type taskExecutionPolicy struct {
	wait           time.Duration
	legacyFallback bool
}

func taskExecutionPolicyOf(h assistantwire.Hello) taskExecutionPolicy {
	policy := taskExecutionPolicy{wait: defaultTaskExecutionWaitSeconds * time.Second, legacyFallback: true}
	if seconds := h.Assistant.TaskExecutionWaitSeconds; seconds != nil && *seconds >= 0 && *seconds <= maxTaskExecutionWaitSeconds {
		policy.wait = time.Duration(*seconds) * time.Second
	}
	if h.Assistant.TaskExecutionLegacyFallback != nil {
		policy.legacyFallback = *h.Assistant.TaskExecutionLegacyFallback
	}
	return policy
}

// WaitTaskExecution runs once, a task execution's device call (TaskExecutionRequest), and again while the transport
// refuses it before delivery for compatibility (a node restarting, or one too old for task execution), for as long as
// the hub's Hello lets the run wait. The root's callDevice asks it only for such a call.
func (c *Component) WaitTaskExecution(ctx context.Context, call assistantwire.DeviceCall, once func() (json.RawMessage, error)) (json.RawMessage, error) {
	policy := taskExecutionPolicyOf(c.host.Hello(ctx))
	deadline := time.Now().Add(policy.wait)
	for {
		res, err := once()
		if !taskExecutionCompatibilityRefusal(call, err) {
			return res, err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, rpc.NotSent(fmt.Errorf("%w: %w", context.DeadlineExceeded, i18n.Err("assistant-schedule.task_execution_wait_timeout")))
		}
		timer := time.NewTimer(min(taskExecutionWaitPoll, remaining))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, rpc.NotSent(ctx.Err())
		case <-timer.C:
		}
	}
}

// TaskExecutionRequest: call is a task execution's (the task's directory, or a send that asks for task execution), the
// calls WaitTaskExecution retries.
func TaskExecutionRequest(call assistantwire.DeviceCall) bool {
	if call.Method == assistantwire.DeviceAssistantDirectory {
		return true
	}
	if call.Method != assistantwire.DeviceAssistantSend {
		return false
	}
	var fields map[string]json.RawMessage
	return json.Unmarshal(call.Params, &fields) == nil && string(fields["task_execution"]) == "true"
}

func taskExecutionCompatibilityRefusal(call assistantwire.DeviceCall, err error) bool {
	if !TaskExecutionRequest(call) {
		return false
	}
	var coded *rpc.Error
	if !errors.As(err, &coded) {
		return false
	}
	if coded.Code == nodeproto.CodeRestarting {
		return true
	}
	if coded.Code != proto.CodeNodeOutdated {
		return false
	}
	if call.Method == assistantwire.DeviceAssistantDirectory {
		return true
	}
	var data struct {
		Capability string `json:"capability"`
	}
	if json.Unmarshal(coded.Data, &data) == nil && data.Capability == devicewire.TaskExecutionCapability {
		return true
	}
	// Compatibility with a manager that predates structured capability data, including the scheduler's isolated peers.
	return strings.Contains(coded.Message, devicewire.TaskExecutionCapability) || strings.Contains(coded.Message, "task execution")
}
