package i18n

import "sync"

// CatalogMatcher tells which of a set of catalog strings a text is worded as, in any language, its placeholders filled
// with anything (a {count} with digits). It reads the text exactly, as DeploymentText does: a text that only quotes part
// of a string, or adds to it, is none of them. For a reader that must know the hub's own words back off a transcript,
// where nothing else marks them (#24235). Safe for concurrent use.
type CatalogMatcher struct{ index func() *templateIndex }

// NewCatalogMatcher matches the catalog keys eligible takes; their templates are built the first time it is used.
func NewCatalogMatcher(eligible func(key string) bool) *CatalogMatcher {
	return &CatalogMatcher{index: sync.OnceValue(func() *templateIndex { return indexTemplates(makeCatalogTemplates(eligible)) })}
}

// Key is the key text is worded as, its plural forms under their base key; "" for none.
func (m *CatalogMatcher) Key(text string) string {
	x := m.index()
	for _, i := range x.candidates(text) {
		if t := &x.forms[i]; t.match(text) != nil {
			return t.key
		}
	}
	return ""
}
