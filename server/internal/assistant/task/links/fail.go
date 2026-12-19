package links

import "github.com/nwverse/persona/server/internal/domainkit/fail"

// Fail is a validation failure in a task link lifecycle value. The zero Fail is nil.
type Fail interface {
	fail.Fail
	linksFail()
}

type invalid struct{ fail.Invalids }

func (invalid) linksFail() {}

func invalidValue(code, part string) Fail {
	return invalid{fail.NewInvalids(fail.NewInvalid(fail.NewCode(code), fail.NewPart(part)))}
}
