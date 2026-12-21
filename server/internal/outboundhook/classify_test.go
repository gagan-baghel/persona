package outboundhook

import (
	"context"
	"errors"
	"testing"
)

func TestFaultClassIsFixedAndBounded(t *testing.T) {
	if got := faultClass(nil); got != "ok" {
		t.Fatalf("faultClass(nil) = %q, want ok", got)
	}
	if got := faultClass(context.Canceled); got != "context_canceled" {
		t.Fatalf("faultClass(Canceled) = %q, want context_canceled", got)
	}
	if got := faultClass(context.DeadlineExceeded); got != "deadline_exceeded" {
		t.Fatalf("faultClass(DeadlineExceeded) = %q, want deadline_exceeded", got)
	}
	// Wrapped context errors still classify by their sentinel.
	if got := faultClass(errors.Join(context.Canceled, errors.New("detail"))); got != "context_canceled" {
		t.Fatalf("faultClass(wrapped canceled) = %q, want context_canceled", got)
	}
	if got := faultClass(errors.New("SECRET_DETAIL")); got != "error(*errors.errorString)" {
		t.Fatalf("faultClass(generic) = %q, want the bounded concrete type", got)
	}
}

func TestPanicClassUsesTypeOnly(t *testing.T) {
	if got := panicClass(nil); got != "panic(nil)" {
		t.Fatalf("panicClass(nil) = %q", got)
	}
	if got := panicClass("SECRET_PANIC_TEXT"); got != "panic(string)" {
		t.Fatalf("panicClass(string) = %q, want panic(string)", got)
	}
	if got := panicClass(errors.New("SECRET_PANIC_ERROR")); got != "panic(*errors.errorString)" {
		t.Fatalf("panicClass(error) = %q", got)
	}
}
