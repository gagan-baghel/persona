package uiplacements

import "github.com/nwverse/persona/server/internal/domainkit/fail"

// Fail is a rejected layout or edit. The zero Fail is nil, meaning no failure.
type Fail interface {
	fail.Fail
	uiplacementsFail()
}

type invalid struct{ fail.Invalid }
type refused struct{ fail.Refusal }
type conflict struct{ fail.Conflict }

func (invalid) uiplacementsFail()  {}
func (refused) uiplacementsFail()  {}
func (conflict) uiplacementsFail() {}

func bad(part string) Fail {
	return invalid{fail.NewInvalid(fail.NewCode("invalid_operation"), fail.NewPart(part))}
}

func denied(code string) Fail { return refused{fail.NewRefusal(fail.NewCode(code))} }
func reread(code string) Fail { return conflict{fail.NewConflict(fail.NewCode(code))} }
