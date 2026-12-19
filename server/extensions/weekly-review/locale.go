package weeklyreview

import (
	"encoding/json"
	"strings"
	"text/template"
)

func resource(name string) []byte {
	data, err := resources.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return data
}

var Locales = map[string][]byte{
	"en": resource("locales/en.json"), "zh-Hans": resource("locales/zh-Hans.json"), "ja": resource("locales/ja.json"),
}

var messages = func() map[string]map[string]string {
	result := make(map[string]map[string]string)
	for lang := range Locales {
		var labels map[string]string
		if err := json.Unmarshal(resource("locales/messages/"+lang+".json"), &labels); err != nil {
			panic(err)
		}
		result[lang] = labels
	}
	return result
}()

func language(locale string) string {
	first, _, _ := strings.Cut(locale, ",")
	first, _, _ = strings.Cut(first, ";")
	base, _, _ := strings.Cut(strings.ReplaceAll(strings.ToLower(strings.TrimSpace(first)), "_", "-"), "-")
	switch base {
	case "zh", "", "*":
		return "zh-Hans"
	case "ja":
		return "ja"
	default:
		return "en"
	}
}

type arguments map[string]string

func textFor(lang, key string, params ...arguments) string {
	labels := messages[lang]
	text := labels[key]
	if len(params) == 0 {
		return text
	}
	if text == "" {
		suffix := "_other"
		if params[0]["count"] == "1" {
			suffix = "_one"
		}
		text = labels[key+suffix]
	}
	var pairs []string
	for name, value := range params[0] {
		pairs = append(pairs, "{"+name+"}", value)
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

type promptData struct {
	Language, Assistant, Title, Period string
	Pages                              []briefPage
}

type briefPage struct {
	Title, Lead, Script string
	Items               []string
}

var templates = func() *template.Template {
	set := template.New("review")
	for _, name := range []string{"digest", "narrative", "meeting"} {
		template.Must(set.New(name).Parse(strings.TrimSuffix(string(resource("prompts/"+name+".md")), "\n")))
	}
	return set
}()

func renderPrompt(name string, data promptData) string {
	var result strings.Builder
	if err := templates.ExecuteTemplate(&result, name, data); err != nil {
		panic(err)
	}
	return result.String()
}
