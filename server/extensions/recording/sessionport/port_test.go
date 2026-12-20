package sessionport

import (
	"context"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// expectedResults is the frozen eleven-method contract, one-to-one with the Core recordinghost.SessionPort use
// cases. The reflect test below fails if a method is added, removed or renamed without updating this boundary.
var expectedResults = map[string]int{
	"SessionTurnSent":         2, // (time.Time, error)
	"SessionTurnUnsent":       0,
	"SessionTurnStopped":      1, // bool
	"SessionTurnRunning":      2, // (bool, error)
	"SessionTurnAgentRunning": 2, // (bool, error)
	"SessionJustMeMark":       1, // func()
	"GuestOf":                 3, // ([]string, bool, error)
	"RoomOf":                  3, // (string, bool, error)
	"GuestSetRoom":            1, // error
	"GuestDrop":               1, // error
	"IsRoom":                  1, // bool
}

// TestPortIsPureBasicTypeContract locks the boundary the Core adapter relies on: Port has exactly the eleven
// session methods and every parameter and result is a standard-library basic type (context.Context, time.Time,
// string, bool, []string, error or func). No server/internal, SDK wire or protobuf type may appear, so a Core
// package can satisfy this interface structurally without importing the extension module.
func TestPortIsPureBasicTypeContract(t *testing.T) {
	portType := reflect.TypeOf((*Port)(nil)).Elem()
	if portType.Kind() != reflect.Interface {
		t.Fatalf("Port is %s, want interface", portType.Kind())
	}
	if got := portType.NumMethod(); got != len(expectedResults) {
		t.Fatalf("Port has %d methods, want %d: the contract changed", got, len(expectedResults))
	}
	seen := map[string]bool{}
	for i := 0; i < portType.NumMethod(); i++ {
		m := portType.Method(i)
		wantResults, ok := expectedResults[m.Name]
		if !ok {
			t.Errorf("unexpected Port method %q; update the frozen contract", m.Name)
			continue
		}
		seen[m.Name] = true
		fn := m.Type
		if fn.NumOut() != wantResults {
			t.Errorf("%s has %d results, want %d", m.Name, fn.NumOut(), wantResults)
		}
		for j := 0; j < fn.NumIn(); j++ {
			if err := validateBasicType(fn.In(j)); err != nil {
				t.Errorf("%s input %d: %v", m.Name, j, err)
			}
		}
		for j := 0; j < fn.NumOut(); j++ {
			if err := validateBasicType(fn.Out(j)); err != nil {
				t.Errorf("%s output %d: %v", m.Name, j, err)
			}
		}
	}
	for name := range expectedResults {
		if !seen[name] {
			t.Errorf("Port is missing method %q", name)
		}
	}
}

// validateBasicType accepts only predeclared basic types and the two standard-library named types the contract uses
// (context.Context and time.Time). Anything from another package path — internal, SDK or proto — is rejected.
func validateBasicType(tt reflect.Type) error {
	if tt.Name() != "" {
		switch tt.PkgPath() {
		case "", "context", "time":
			return nil
		default:
			return fmt.Errorf("type %s comes from non-stdlib package %q", tt.String(), tt.PkgPath())
		}
	}
	switch tt.Kind() {
	case reflect.Slice, reflect.Array, reflect.Pointer:
		return validateBasicType(tt.Elem())
	case reflect.Func:
		for i := 0; i < tt.NumIn(); i++ {
			if err := validateBasicType(tt.In(i)); err != nil {
				return err
			}
		}
		for i := 0; i < tt.NumOut(); i++ {
			if err := validateBasicType(tt.Out(i)); err != nil {
				return err
			}
		}
		return nil
	default:
		// Unnamed basic kinds (string, bool, ...) and the empty interface are fine.
		return nil
	}
}

// TestPortSourceImportsStdlibOnly parses port.go and asserts it imports only context and time. The repository's
// TestNoPrivateServerImports additionally walks the whole extension tree; this focused check pins the port file.
func TestPortSourceImportsStdlibOnly(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filepath.Join(dir, "port.go"), nil, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("parse port.go: %v", err)
	}
	for _, imp := range f.Imports {
		path := imp.Path.Value
		path = path[1 : len(path)-1]
		if path != "context" && path != "time" {
			t.Errorf("port.go imports %q; the port may depend only on context and time", path)
		}
	}
}

// stubPort is a pure standard-library implementation used only to prove the interface is independently
// satisfiable with basic types. The Core adapter carries the real behaviour.
type stubPort struct{}

var _ Port = (*stubPort)(nil)

func (stubPort) SessionTurnSent(context.Context, string, string, string, bool) (time.Time, error) {
	return time.Time{}, nil
}

func (stubPort) SessionTurnUnsent(string, string, time.Time) {}

func (stubPort) SessionTurnStopped(string, string, time.Time, string, bool) bool { return false }

func (stubPort) SessionTurnRunning(context.Context, string, string) (bool, error) { return false, nil }

func (stubPort) SessionTurnAgentRunning(context.Context, string) (bool, error) { return false, nil }

func (stubPort) SessionJustMeMark(string, string) func() { return func() {} }

func (stubPort) GuestOf(context.Context, string, string) ([]string, bool, error) {
	return nil, false, nil
}

func (stubPort) RoomOf(context.Context, string, string) (string, bool, error) {
	return "", false, nil
}

func (stubPort) GuestSetRoom(context.Context, string, string, string, ...string) error { return nil }

func (stubPort) GuestDrop(context.Context, string) error { return nil }

func (stubPort) IsRoom(string) bool { return false }
