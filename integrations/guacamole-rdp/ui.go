package main

import (
	"embed"
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
)

//go:embed l10n/*.json
var localeFiles embed.FS

type desktopText struct {
	Open    string `json:"open"`
	Offline string `json:"offline"`
}

var desktopTexts = loadDesktopTexts()

func loadDesktopTexts() map[string]desktopText {
	texts := make(map[string]desktopText, 3)
	for _, language := range []string{"en", "zh-Hans", "ja"} {
		raw, err := localeFiles.ReadFile("l10n/" + language + ".json")
		if err != nil {
			panic(err)
		}
		var catalog struct {
			Desktop desktopText `json:"desktop"`
		}
		if err := json.Unmarshal(raw, &catalog); err != nil {
			panic(err)
		}
		if catalog.Desktop.Open == "" || catalog.Desktop.Offline == "" {
			panic("remote desktop translation is incomplete: " + language)
		}
		texts[language] = catalog.Desktop
	}
	return texts
}

func desktopLanguage(locale string) string {
	switch base, _, _ := strings.Cut(strings.ToLower(locale), "-"); base {
	case "zh":
		return "zh-Hans"
	case "ja":
		return "ja"
	default:
		return "en"
	}
}

func noDesktop() error {
	return &ext.Error{Code: wire.ErrorCodeUnsupported, Message: "no remote desktop is available for this page"}
}

func machineSection(cfg config, manager string, request *ext.UIRequest) (*wire.View, error) {
	machine := request.Machine
	if request.Placement != wire.PlacementMachineSection || request.Platform != wire.PlatformWeb || machine == nil || cfg.ViewerURL == nil {
		return nil, noDesktop()
	}
	if _, mapped := cfg.Targets[machine.ID]; !mapped {
		return nil, noDesktop()
	}

	language := desktopLanguage(request.Locale)
	words := desktopTexts[language]
	item := wire.Component{Type: wire.ComponentText, Text: words.Offline}
	if machine.Online {
		viewer := *cfg.ViewerURL
		query := viewer.Query()
		query.Set("machine", machine.ID)
		query.Set("lang", language)
		query.Set("manager", manager)
		viewer.RawQuery = query.Encode()
		item = wire.Component{Type: wire.ComponentLink, Title: words.Open, URL: viewer.String()}
	}
	return &wire.View{
		Sections:     []wire.Section{{Items: []wire.Component{item}}},
		RefreshAfter: 30,
	}, nil
}
