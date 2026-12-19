package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/clitext"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/operations/profileexport"
)

func runProfile(ctx context.Context, args []string, out io.Writer) error {
	lang := i18n.Terminal()
	usage := i18n.T(lang, "profile-cli.usage", i18n.Args{"command": named("personad profile export")})
	if len(args) == 1 && isHelpArg(args[0]) || len(args) == 2 && args[0] == "export" && isHelpArg(args[1]) {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	if len(args) == 0 || args[0] != "export" {
		return usageError(usage)
	}
	flags := flag.NewFlagSet("profile export", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	manager := flags.String("manager", assistantwire.AssistantID, "")
	output := flags.String("output", "", "")
	format := flags.String("format", "", "")
	kb := flags.String("include-kb", "no-chats", "")
	todos := flags.Bool("include-todos", true, "")
	extensions := flags.Bool("include-extension-data", true, "")
	database := flags.String("database-url", "", "")
	managerDatabase := flags.String("manager-database-url", "", "")
	dryRun := flags.Bool("dry-run", false, "")
	asJSON := flags.Bool("json", false, "")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
		return usageError(usage)
	}
	if strings.TrimSpace(*manager) == "" || !*dryRun && *output == "" ||
		!slices.Contains([]string{"", "dir", "tar.gz"}, *format) || !slices.Contains([]string{"no-chats", "all", "none"}, *kb) {
		return usageError(usage)
	}
	result, err := profileexport.Export(ctx, identity.HomeDir(), *output,
		profileexport.ManagerID(*manager), profileexport.Format(*format), profileexport.KBMode(*kb),
		profileexport.IncludeTodos(*todos), profileexport.IncludeExtensionData(*extensions),
		profileexport.DatabaseURL(*database), profileexport.ManagerDatabaseURL(*managerDatabase), profileexport.DryRun(*dryRun))
	if err != nil {
		return fmt.Errorf("%s: %w", i18n.T(lang, "profile-cli.failed"), err)
	}
	if *asJSON {
		return json.NewEncoder(out).Encode(map[string]any{
			"dry_run": *dryRun, "manager_id": result.ManagerID, "format": result.Format, "kb_mode": result.KBMode,
			"include_todos": result.IncludeTodos, "include_extension_data": result.IncludeExtensionData,
			"summary": result.Summary, "skipped": result.Skipped,
		})
	}
	var status string
	if *dryRun {
		status = i18n.T(lang, "profile-cli.preview")
	} else {
		status = i18n.T(lang, "profile-cli.saved", i18n.Args{"path": clitext.Inert(*output)})
	}
	counts := result.Summary
	_, err = fmt.Fprintln(out, status, i18n.T(lang, "profile-cli.summary", i18n.Args{
		"manager": clitext.Inert(result.ManagerID), "format": result.Format, "files": counts.Files, "bytes": counts.Bytes,
		"todos": counts.OpenTodos, "extensions": counts.Extensions, "credentials": counts.Credentials, "skipped": counts.SkippedFiles,
	}))
	return err
}
