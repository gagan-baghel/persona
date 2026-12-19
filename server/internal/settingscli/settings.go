// Package settingscli is personad's `settings` command: an owner previews or applies shared settings
// through the hub's REST API. It links the hub client, so it stays out of the hub's own program (internal/hubcli).
//
//persona:layer application
package settingscli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/clitext"
	"github.com/nwverse/persona/server/internal/hubclient"
	"github.com/nwverse/persona/server/internal/i18n"
)

const fontSettingsPath = "/api/v1/settings/web-fonts"

// Settings dispatches shared font and assistant settings.
func Settings(ctx context.Context, args []string, out io.Writer) error {
	if len(args) > 0 && args[0] == "fonts" {
		return fonts(ctx, args[1:], out)
	}
	return assistantSettings(ctx, args, out)
}

func fonts(ctx context.Context, args []string, out io.Writer) error {
	usage := clitext.Named("usage: personad settings fonts --hub URL --token-file PATH [--apply] [sans|mono PRESET [FAMILY]]")
	f := flag.NewFlagSet("fonts", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	hub := f.String("hub", "", "")
	file := f.String("token-file", "", "")
	apply := f.Bool("apply", false, "")
	if err := f.Parse(args); errors.Is(err, flag.ErrHelp) {
		_, err = fmt.Fprintf(out, "%s\nOmit the role to read both choices. A change is previewed unless --apply is supplied. Only custom takes a family name. Use default to reset.\nsans: %v or custom\nmono: %v or custom\n", usage, assistantwire.WebFontPresets("sans"), assistantwire.WebFontPresets("mono"))
		return err
	} else if err != nil || *file == "" || f.NArg() == 1 || f.NArg() > 3 || (*apply && f.NArg() == 0) {
		return clitext.UsageError(usage)
	}
	type choice struct {
		Preset string `json:"preset"`
		Family string `json:"family,omitempty"`
	}
	role := f.Arg(0)
	next := choice{Preset: f.Arg(1), Family: f.Arg(2)}
	if f.NArg() > 0 {
		allowed := assistantwire.WebFontPresets(role)
		if len(allowed) == 0 {
			return clitext.UsageError(usage)
		}
		if next.Preset == "custom" {
			var ok bool
			if next.Family, ok = assistantwire.NormalizeWebFontFamily(next.Family); !ok {
				return clitext.UsageError(usage)
			}
		} else if f.NArg() != 2 || !slices.Contains(allowed, next.Preset) {
			return clitext.UsageError(usage)
		}
	}
	base, err := hubclient.BaseURL(*hub)
	if err != nil {
		return clitext.UsageError(usage)
	}
	token, err := hubclient.Token(*file, "")
	if err != nil {
		return errors.New("cannot read the hub token file")
	}
	client := hubclient.New(base, token, i18n.Terminal(), 10*time.Second)
	var current map[string]choice
	if _, err := client.JSON(ctx, http.MethodGet, fontSettingsPath, nil, 4096, &current); err != nil {
		return err
	}
	if current["sans"].Preset == "" || current["mono"].Preset == "" {
		return hubclient.ErrResponse
	}
	if f.NArg() == 0 {
		return json.NewEncoder(out).Encode(current)
	}
	before := current[role]
	if *apply && before != next {
		payload, _ := json.Marshal(map[string]choice{role: next})
		var saved map[string]choice
		if err := client.PutJSON(ctx, fontSettingsPath, payload, 4096, &saved); err != nil {
			return err
		}
		if saved[role] != next {
			return errors.New("font change unconfirmed, read the setting again")
		}
	}
	return json.NewEncoder(out).Encode(map[string]any{"role": role, "before": before, "after": next, "applied": *apply})
}
