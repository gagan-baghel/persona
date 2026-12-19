package schedule

import (
	"errors"
	"testing"
)

func TestPermanentPreDeliveryRefusal(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"bare 400 invalid argument", errors.New("API Error: 400 INVALID_ARGUMENT (code 400): Request contains an invalid argument."), true},
		{"invalid argument without the status", errors.New("Request contains an invalid argument."), true},
		{"context overflow", errors.New("prompt is too long: 1200000 tokens"), true},
		{"invalid media", errors.New("INVALID_MEDIA: the image could not be decoded"), true},
		{"missing model", errors.New("model_not_found"), true},
		{"auth refused", errors.New("invalid api key"), true},
		{"service unavailable", errors.New("API Error: 503 Service Unavailable"), false},
		{"rate limited", errors.New("429 too many requests"), false},
		{"network jitter", errors.New("connection reset by peer"), false},
		{"deadline", errors.New("context deadline exceeded"), false},
		{"empty", errors.New(""), false},
		{"nil", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := permanentPreDeliveryRefusal(tc.err); got != tc.want {
				t.Fatalf("permanentPreDeliveryRefusal(%v) = %t, want %t", tc.err, got, tc.want)
			}
		})
	}
}

// A one-off is replayed after a failure that may pass, and not after one the same request cannot get past.
func TestOneOffRetryAllowed(t *testing.T) {
	if oneOffRetryAllowed(errors.New("API Error: 400 INVALID_ARGUMENT")) {
		t.Fatal("a bare 400 was replayed")
	}
	if !oneOffRetryAllowed(errors.New("API Error: 503 Service Unavailable")) {
		t.Fatal("a transient 503 was not replayed")
	}
	if !oneOffRetryAllowed(nil) {
		t.Fatal("an unknown cause kept its retry")
	}
}

// The high-context loop: a one-off follow-up refused with a bare 400 keeps its failure notice and is not queued for
// the unchanged replay.
func TestOneOffNotStartedSkipsAPermanentRefusal(t *testing.T) {
	c, _, _ := newTransientHarness(t, "fu", t.Context())
	task := Task{ID: "fu", Title: "Renewal", Repeat: RepeatOnce}
	run := ScheduleRun{ID: "run_1", RefID: "fu", Status: RunFailed}
	c.oneOffNotStarted(t.Context(), task, run, errors.New("API Error: 400 INVALID_ARGUMENT (code 400): Request contains an invalid argument."))
	doc, err := c.ReadDelayedWaits(t.Context())
	if err != nil {
		t.Fatalf("ReadDelayedWaits: %v", err)
	}
	for _, w := range doc.Waits {
		if w.Kind == DelayedOneOffRetry {
			t.Fatalf("a permanent refusal was queued for replay: %+v", w)
		}
	}
}
