// Package i18n renders Mail's existing localized errors and approval summaries.
//
//persona:layer library
package i18n

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type Lang = string

const (
	En      Lang = "en"
	Ja      Lang = "ja"
	ZhHans  Lang = "zh-Hans"
	Default      = ZhHans
)

type Args map[string]any
type key struct{}

func With(ctx context.Context, l Lang) context.Context { return context.WithValue(ctx, key{}, l) }

func From(ctx context.Context) Lang { l, _ := ctx.Value(key{}).(Lang); return l }

func FromRequest(r *http.Request) Lang {
	tag := strings.ToLower(r.Header.Get("Accept-Language"))
	switch {
	case strings.HasPrefix(tag, "zh"):
		return ZhHans
	case strings.HasPrefix(tag, "ja"):
		return Ja
	}
	return En
}

func OfWriter(w http.ResponseWriter) Lang {
	if c, ok := w.(interface{ Lang() Lang }); ok {
		return c.Lang()
	}
	return ""
}

//go:embed messages.json
var catalog []byte
var messages map[Lang]map[string]string

func init() {
	if err := json.Unmarshal(catalog, &messages); err != nil {
		panic(err)
	}
}

func T(lang Lang, key string, args ...Args) string {
	if lang == "" {
		lang = Default
	}
	s := messages[lang][key]
	if s == "" {
		s = messages[En][key]
	}
	if len(args) == 0 {
		return s
	}
	var pairs []string
	for name, value := range args[0] {
		pairs = append(pairs, "{"+name+"}", fmt.Sprint(value))
	}
	return strings.NewReplacer(pairs...).Replace(s)
}

type message struct{ key string }

func (m message) Error() string { return m.Text(En) }

func (m message) Text(l Lang) string { return T(l, m.key) }

func ErrEnglish(key string) error { return message{key} }

func Localize(err error, l Lang) string {
	if e, ok := err.(interface{ Text(Lang) string }); ok && l != "" {
		return e.Text(l)
	}
	return err.Error()
}
