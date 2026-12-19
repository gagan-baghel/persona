package main

import (
	"embed"
	"encoding/json"
)

// The words a run itself produces (the stretch alert title) live in the same l10n/<language>.json resources as the
// manifest's translated titles. The hub's manifest translation loader reads only the manifest-text sections and
// ignores this "alerts" section; the program embeds the files and selects the title with the run's
// ScheduleRunParams.Language, which the wire contract limits to en, zh-Hans and ja.
//
//go:embed l10n/*.json
var l10nFS embed.FS

// l10nFile is the subset of one l10n/<language>.json the program reads at runtime. The manifest sections are owned
// by the hub's extension l10n loader and are not needed here.
type l10nFile struct {
	Alerts map[string]string `json:"alerts"`
}

// The three owner languages the schedule.run language contract (sdk/go/wire/schema/schedule.schema.json) allows.
const (
	langEN     = "en"
	langZhHans = "zh-Hans"
	langJA     = "ja"
)

// stretchAlertTitles maps each supported language id to the localized stretch alert title loaded from its resource
// file. English is the source wording and also the fallback for a language id the resources do not cover.
var stretchAlertTitles = loadStretchAlertTitles()

func loadStretchAlertTitles() map[string]string {
	titles := make(map[string]string, 3)
	for _, lang := range []string{langEN, langZhHans, langJA} {
		raw, err := l10nFS.ReadFile("l10n/" + lang + ".json")
		if err != nil {
			panic("reminders: missing embedded l10n/" + lang + ".json: " + err.Error())
		}
		var tr l10nFile
		if err := json.Unmarshal(raw, &tr); err != nil {
			panic("reminders: invalid l10n/" + lang + ".json: " + err.Error())
		}
		if title := tr.Alerts[categoryStretch]; title != "" {
			titles[lang] = title
		}
	}
	return titles
}

// stretchAlertTitleFor returns the stretch alert title in the owner's language. An unknown or empty language (for
// example an older caller that omits the field) gets the English source title "Time to stretch".
func stretchAlertTitleFor(language string) string {
	if title := stretchAlertTitles[language]; title != "" {
		return title
	}
	return stretchAlertTitleEN
}
