package nodecmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/nwverse/persona/server/internal/agentexec/agy/profile"
	"github.com/nwverse/persona/server/internal/node"
)

const agyProfileUsage = `  personad node agy-profile add <id> [--name <name>] [--priority <priority>]
  personad node agy-profile login <id> [--no-browser]
  personad node agy-profile import <id> --token-file <path> [--replace]
  personad node agy-profile status [<id>] [--json]
  personad node agy-profile remove <id> [--purge]`

func runAgyProfile(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	usage := Named(agyProfileUsage)
	if len(args) == 0 {
		return UsageError(usage)
	}
	if IsHelpArg(args[0]) {
		_, err := fmt.Fprintln(out, usage)
		return err
	}

	flags := flag.NewFlagSet("agy-profile "+args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var name, tokenFile string
	var priority int
	var noBrowser, asJSON, purge, replace bool
	switch args[0] {
	case "add":
		flags.StringVar(&name, "name", "", "")
		flags.IntVar(&priority, "priority", 0, "")
	case "login":
		flags.BoolVar(&noBrowser, "no-browser", false, "")
	case "import":
		flags.StringVar(&tokenFile, "token-file", "", "")
		flags.BoolVar(&replace, "replace", false, "")
	case "status":
		flags.BoolVar(&asJSON, "json", false, "")
	case "remove":
		flags.BoolVar(&purge, "purge", false, "")
	default:
		return UsageError(usage)
	}

	ids, err := agyProfileArgs(flags, args[1:])
	if errors.Is(err, flag.ErrHelp) {
		_, err = fmt.Fprintln(out, usage)
		return err
	}
	if err != nil || len(ids) > 1 || len(ids) == 0 && args[0] != "status" || len(ids) == 1 && ids[0] == "" ||
		args[0] == "import" && tokenFile == "" {
		return UsageError(usage)
	}
	var id string
	if len(ids) == 1 {
		id = ids[0]
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}

	switch args[0] {
	case "add":
		return node.AddAgyProfile(home, id, name, priority)
	case "login":
		return node.LoginAgyProfile(ctx, home, id, noBrowser, in, out)
	case "import":
		identity, err := profile.ImportToken(home, id, tokenFile, replace)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "agy@%s\tsigned_in=true\t%s\n", id, identity)
		return err
	case "status":
		return node.WriteAgyProfileStatus(home, id, asJSON, out)
	case "remove":
		return node.RemoveAgyProfile(home, id, purge)
	}
	return UsageError(usage)
}

func agyProfileArgs(flags *flag.FlagSet, args []string) ([]string, error) {
	var tail []string
	if separator := slices.Index(args, "--"); separator >= 0 {
		tail, args = args[separator+1:], args[:separator]
	}
	var positional []string
	for {
		if err := flags.Parse(args); err != nil {
			return nil, err
		}
		args = flags.Args()
		if len(args) == 0 {
			return append(positional, tail...), nil
		}
		positional, args = append(positional, args[0]), args[1:]
	}
}
