package netdiag

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestNetExposeMissingFileExposesNothing(t *testing.T) {
	ports, err := LoadNetExpose(NetExposePath(t.TempDir()))
	if err != nil || ports == nil || len(ports) != 0 {
		t.Fatalf("missing file: %v, %v; want an empty list", ports, err)
	}
}

func TestNetExposeRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	path := NetExposePath(dir)
	if err := SaveNetExpose(path, []int{8080, 22, 8080, 5432}); err != nil {
		t.Fatal(err)
	}
	ports, err := LoadNetExpose(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int{22, 5432, 8080}; !slices.Equal(ports, want) {
		t.Fatalf("ports %v, want %v", ports, want)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v, want 0600", fi.Mode().Perm())
		}
	}
	if err := SaveNetExpose(path, nil); err != nil {
		t.Fatal(err)
	}
	if ports, err := LoadNetExpose(path); err != nil || len(ports) != 0 {
		t.Fatalf("after clearing: %v, %v", ports, err)
	}
}

func TestNetExposeRefusesBadPorts(t *testing.T) {
	path := NetExposePath(t.TempDir())
	for _, ports := range [][]int{{0}, {-1}, {65536}, {22, 70000}} {
		if err := SaveNetExpose(path, ports); err == nil {
			t.Errorf("SaveNetExpose(%v) saved", ports)
		}
	}
	many := make([]int, netExposeMost+1)
	for i := range many {
		many[i] = 1000 + i
	}
	if err := SaveNetExpose(path, many); err == nil {
		t.Error("saved more than netExposeMost ports")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a refused save left a file: %v", err)
	}
}

// A file that cannot be read as the list is an error, so the node exposes nothing rather than a guess.
func TestNetExposeUnreadableFileIsAnError(t *testing.T) {
	path := NetExposePath(t.TempDir())
	for _, body := range []string{`{"ports":[22,"x"]}`, `not json`, `{"ports":[0]}`, `{"ports":[99999]}`} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if ports, err := LoadNetExpose(path); err == nil {
			t.Errorf("%s: read as %v", body, ports)
		}
	}
}
