package hubcli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/bus"
)

func TestPeerTokenCommands(t *testing.T) {
	for _, tc := range []struct {
		name, command   string
		args            []string
		role, id, label string
		help            bool
	}{
		{name: "component", command: "component-token", args: []string{"cap-workspace", "Workspace Bridge"}, role: bus.RoleComponent, id: "cap-workspace", label: "Workspace Bridge"},
		{name: "carrier default", command: "carrier-token", role: bus.RoleManager, id: "carrier"},
		{name: "named carrier", command: "carrier-token", args: []string{"carrier-two", "Second carrier"}, role: bus.RoleManager, id: "carrier-two", label: "Second carrier"},
		{name: "missing component ID", command: "component-token"},
		{name: "empty carrier ID", command: "carrier-token", args: []string{""}},
		{name: "component reserved", command: "component-token", args: []string{"assistant"}},
		{name: "carrier reserved", command: "carrier-token", args: []string{"assistant"}},
		{name: "unsafe ID", command: "component-token", args: []string{"../bridge"}},
		{name: "uppercase ID", command: "carrier-token", args: []string{"Carrier"}},
		{name: "long ID", command: "component-token", args: []string{strings.Repeat("a", 33)}},
		{name: "extra positionals", command: "carrier-token", args: []string{"carrier", "Name", "extra"}},
		{name: "help", command: "component-token", args: []string{"--help"}, help: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			called := false
			err := peerToken(t.Context(), tc.command, tc.args, &out, func(_ context.Context, role, id, name string, w io.Writer) error {
				called = true
				if role != tc.role || id != tc.id || name != tc.label {
					t.Errorf("issue %q, %q, %q, want %q, %q, %q", role, id, name, tc.role, tc.id, tc.label)
				}
				_, err := fmt.Fprintln(w, "test-bus-token")
				return err
			})
			switch {
			case tc.help:
				if err != nil || called || !strings.Contains(out.String(), "component-token <id> [name]") {
					t.Fatalf("help: err=%v called=%t stdout=%q", err, called, out.String())
				}
			case tc.role == "":
				if err == nil || called || out.Len() > 0 || !strings.Contains(err.Error(), tc.command) {
					t.Fatalf("invalid command: err=%v called=%t stdout=%q", err, called, out.String())
				}
			default:
				if err != nil || !called || out.String() != "test-bus-token\n" {
					t.Fatalf("valid command: err=%v called=%t stdout=%q", err, called, out.String())
				}
			}
		})
	}
}
