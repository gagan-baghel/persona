// Package answerlang is the language the assistant asks an agent to answer in, and the language the inbox's
// summaries and the conversations' titles are written in. The root package names it in about a hundred prompts and
// two components ask their Host for it, so it is one function here rather than an interface method (#24453).
//
// It computes from the locale it is handed, so it is a library: it does nothing of its own for an application layer
// to show (docs/server/architecture.md "Layers").
//
//persona:layer library
package answerlang

import "github.com/nwverse/persona/server/internal/i18n"

// Of is what the CLAUDE.md asks the assistant to answer in for locale: the user's language by its own name, "" for
// zh-Hans (the prompts then say "use Chinese", as they did before i18n).
func Of(locale string) string {
	l := i18n.Lang(locale)
	if !i18n.Valid(l) || l == i18n.ZhHans {
		return ""
	}
	return l.Name()
}
