package triage

import "time"

func init() {
	retryWait = time.Millisecond                                                     // a failing call is tried again at once in tests
	clock = func() time.Time { return time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC) } // the batches' "sorted_at", for the goldens
}

// RenewEvery makes t renew its round's lease every d (renewEvery in production).
func RenewEvery(t *Triage, d time.Duration) { t.renew = d }

// ErrLeaseLost is the error of a round whose lease another holder took over.
var ErrLeaseLost = errLeaseLost

var Due = (*Triage).due
var Sort = (*Triage).sort

// WindowDone is closed when t's latest window run ends.
func WindowDone(t *Triage) <-chan struct{} {
	t.wmu.Lock()
	defer t.wmu.Unlock()
	return t.win.done
}

// Retryable says whether a failed model call is made again.
var Retryable = retryable

// AnswerSchema is the JSON Schema a batch's answer must match, as sent to the model.
var AnswerSchema = answerSchemaBody

// InputMax is the most bytes of input one call is sent.
const InputMax = inputMax

// ReplyMax is how much of an assistant reply the model is shown, in characters.
const ReplyMax = replyMax

// Tick makes t's loop look at the queue every d (tick in production); set it before t's loop runs.
func Tick(t *Triage, d time.Duration) { t.tick = d }

// SetNow makes now t's clock for the supervisors it wakes (time.Now in production); set it before t's loop runs.
func SetNow(t *Triage, now func() time.Time) { t.now = now }

// Flush tells the lines held for the supervisors told long enough ago, as the loop does at each tick.
var Flush = (*Triage).flush
