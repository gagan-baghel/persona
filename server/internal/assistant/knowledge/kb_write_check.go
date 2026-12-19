package knowledge

import "context"

type kbWriteCheckKey struct{}

// WithKBWriteCheck attaches the sensitivity check for knowledge-base write text to ctx.
func WithKBWriteCheck(ctx context.Context, check func(text string) error) context.Context {
	return context.WithValue(ctx, kbWriteCheckKey{}, check)
}

// KBWriteCheckOf returns the attached knowledge-base write-text check, or nil.
func KBWriteCheckOf(ctx context.Context) func(text string) error {
	check, _ := ctx.Value(kbWriteCheckKey{}).(func(text string) error)
	return check
}
