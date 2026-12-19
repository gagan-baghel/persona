package codexapptest

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/nwverse/persona/server/internal/osproc"
)

func FallbackCLI(t *testing.T, home, list, add, help string, exit int, diagnostic string) string {
	t.Helper()
	cli := filepath.Join(t.TempDir(), "codex")
	script := `#!/bin/sh
if [ "$1" = queue ]; then
  if [ "$2" = --help ]; then
    printf 'probe\n' >> "$CODEX_HOME/help-probes"
    printf '%s' "$CODEX_HOME" > "$CODEX_HOME/help-home"
    printf '%s\n' ` + osproc.ShellQuote(help) + `
    exit 0
  fi
  printf '%s' "$CODEX_HOME" > "$CODEX_HOME/cli-home"
  printf '%s\n' "$@" > "$CODEX_HOME/cli-args"
  printf '%s\n' ` + osproc.ShellQuote(diagnostic) + `
  exit ` + strconv.Itoa(exit) + `
fi
while IFS= read -r line; do
  printf '%s\n' "$line" >> "$CODEX_HOME/requests"
  case "$line" in
    *'"method":"initialize"'*) printf '%s\n' '{"id":1,"result":{}}';;
    *'"method":"thread/queue/list"'*) printf '%s\n' ` + osproc.ShellQuote(list) + `;;
    *'"method":"thread/queue/add"'*) ` + add + `;;
  esac
done
`
	if err := os.WriteFile(cli, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return cli
}
