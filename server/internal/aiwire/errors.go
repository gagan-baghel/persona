package aiwire

import "errors"

// What a model's reply can fail at when a JSON answer was asked for. The client (internal/ai) returns these values
// under the same names; they are declared here so that a feature module can tell them apart without importing the
// client.
var (
	// ErrNoObject: the reply holds no JSON object at all.
	ErrNoObject = errors.New("ai: no JSON object in reply")
	// ErrUnterminated: the reply's JSON object never closes (and the reply was not cut off at max_tokens).
	ErrUnterminated = errors.New("ai: unterminated JSON object in reply")
	// ErrTruncated: the reply stopped at max_tokens before the answer was complete, even with the room doubled.
	ErrTruncated = errors.New("ai: reply cut off at max_tokens")
	// ErrRefused: the model declined the request (the Messages API's stop_reason "refusal").
	ErrRefused = errors.New("ai: the model declined to answer")
)

// ErrNotConfigured says a request had no model to go to (nothing set up for it). The message is shown in the app as
// is (e.g. under "AI Draft Reply"), so it says where to fix it there. internal/ai keeps it under its old name.
var ErrNotConfigured = errors.New("还没有能直接调用的模型：在 设置 › 模型供应商 添加带 Key 的接入，再到 设置 › 模型配置 为这项选择它" +
	`（或在助手的 manager.json 写 "ai"）`)

// pausedError is implemented by internal/ai's *PausedError: the request was not sent because its provider connection
// is held (quota or concurrency). The marker lets a neutral caller classify the hold without importing internal/ai.
type pausedError interface {
	ModelPaused()
}

// IsNotConfigured tells a request that had no model to go to (nothing set up for it) from one that failed.
func IsNotConfigured(err error) bool { return errors.Is(err, ErrNotConfigured) }

// IsPaused tells a put-off request from a failed one.
func IsPaused(err error) bool {
	var p pausedError
	return errors.As(err, &p)
}

// ModelUnavailable reports err as a model that cannot answer right now: nothing configured for the purpose, or the
// provider connection is held (quota or busy). A neutral feature module classifies its model errors with this instead
// of importing internal/ai.
func ModelUnavailable(err error) bool {
	return IsNotConfigured(err) || IsPaused(err)
}
