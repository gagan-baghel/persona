package inboxfollow

import "github.com/nwverse/persona/server/internal/domainkit/fail"

// Fail is a validation failure in an Inbox follow-up value or target specification. The zero Fail is nil.
type Fail interface {
	fail.Fail
	inboxfollowFail()
}

type invalid struct{ fail.Invalids }

func (invalid) inboxfollowFail() {}

func invalidValue(code, part string) Fail {
	return invalid{fail.NewInvalids(fail.NewInvalid(fail.NewCode(code), fail.NewPart(part)))}
}

func invalidParts(parts []fail.Invalid) Fail {
	all := fail.NewInvalids(parts[0])
	for _, p := range parts[1:] {
		all = all.With(p)
	}
	return invalid{all}
}

func wrong(parts []fail.Invalid, ok bool, code, part string) []fail.Invalid {
	if ok {
		return parts
	}
	return append(parts, fail.NewInvalid(fail.NewCode(code), fail.NewPart(part)))
}
