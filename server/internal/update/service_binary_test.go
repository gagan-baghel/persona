package update

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestBinaryStampChangedAndWrite(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "persona-manager")
	stamp := filepath.Join(dir, "state", ".service-binary.sha256")

	// Missing binary: inconclusive (ok=false, changed=false).
	if sum, changed, ok := BinaryStampChanged(stamp, bin); ok || changed || sum != "" {
		t.Fatalf("missing bin = (%q, %v, %v), want (\"\", false, false)", sum, changed, ok)
	}

	if err := os.WriteFile(bin, []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	sum1, changed, ok := BinaryStampChanged(stamp, bin)
	if !ok || !changed || sum1 == "" {
		t.Fatalf("no stamp yet = (%q, %v, %v), want changed", sum1, changed, ok)
	}
	WriteBinaryStamp(stamp, sum1)

	sum1Again, changed, ok := BinaryStampChanged(stamp, bin)
	if !ok || changed || sum1Again != sum1 {
		t.Fatalf("matching stamp = (%q, %v, %v), want unchanged", sum1Again, changed, ok)
	}

	if err := os.WriteFile(bin, []byte("v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	sum2, changed, ok := BinaryStampChanged(stamp, bin)
	if !ok || !changed || sum2 == "" || sum2 == sum1 {
		t.Fatalf("after binary change = (%q, %v, %v), want changed", sum2, changed, ok)
	}
}

func TestLinuxExecutableState(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "persona-manager")
	oldCopy := filepath.Join(dir, "persona-manager.prev")
	otherProg := filepath.Join(dir, "wrapper")
	for p, body := range map[string]string{target: "v2", oldCopy: "v1", otherProg: "wrap"} {
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	targetInfo, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	oldInfo, err := os.Stat(oldCopy)
	if err != nil {
		t.Fatal(err)
	}
	otherInfo, err := os.Stat(otherProg)
	if err != nil {
		t.Fatal(err)
	}

	// Deleted running exe is always stale, even without FileInfo.
	if stale, current := LinuxExecutableState(target, true, nil, target, false); !stale || current {
		t.Fatalf("deleted exe = (%v, %v), want (true, false)", stale, current)
	}
	// Exact same file is current.
	if stale, current := LinuxExecutableState(target, false, targetInfo, target, false); stale || !current {
		t.Fatalf("same file = (%v, %v), want (false, true)", stale, current)
	}
	// Same path but different inode (replaced on disk) is stale.
	if stale, current := LinuxExecutableState(target, false, oldInfo, target, false); !stale || current {
		t.Fatalf("replaced inode = (%v, %v), want (true, false)", stale, current)
	}
	// Running .prev copy is stale even with allowDifferentProgram=true.
	if stale, current := LinuxExecutableState(oldCopy, false, oldInfo, target, true); !stale || current {
		t.Fatalf(".prev exe = (%v, %v), want (true, false)", stale, current)
	}
	// Running another Persona binary is stale when allowDifferentProgram=false, inconclusive when true.
	personad := filepath.Join(dir, "personad")
	if err := os.WriteFile(personad, []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	personadInfo, _ := os.Stat(personad)
	if stale, current := LinuxExecutableState(personad, false, personadInfo, target, false); !stale || current {
		t.Fatalf("different persona program (disallow) = (%v, %v), want (true, false)", stale, current)
	}
	if stale, current := LinuxExecutableState(personad, false, personadInfo, target, true); stale || current {
		t.Fatalf("different persona program (allow) = (%v, %v), want (false, false)", stale, current)
	}
	// Unrelated wrapper program is inconclusive.
	if stale, current := LinuxExecutableState(otherProg, false, otherInfo, target, false); stale || current {
		t.Fatalf("wrapper exe = (%v, %v), want (false, false)", stale, current)
	}
}

func TestParseLaunchdRunningPID(t *testing.T) {
	running := "gui/501/com.persona.manager.assistant = {\n\tstate = running\n\tprogram = /Users/me/.persona/bin/persona-manager\n\tpid = 4321\n}\n"
	if pid, prog := ParseLaunchdRunningPID(running); pid != 4321 || prog != "/Users/me/.persona/bin/persona-manager" {
		t.Fatalf("running = (%d, %q)", pid, prog)
	}
	waiting := "gui/501/com.persona.manager.assistant = {\n\tstate = waiting\n\tprogram = /Users/me/.persona/bin/persona-manager\n}\n"
	if pid, prog := ParseLaunchdRunningPID(waiting); pid != 0 || prog != "/Users/me/.persona/bin/persona-manager" {
		t.Fatalf("waiting = (%d, %q)", pid, prog)
	}
}

func TestLaunchdExecutableState(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix stat dev/ino")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "persona-manager")
	if err := os.WriteFile(target, []byte("v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	dev, ino, ok := FileDevIno(info)
	if !ok {
		t.Fatal("fileDevIno returned ok=false")
	}

	// Matching dev/ino: current.
	currentLsof := fmt.Sprintf("p4321\x00\nftxt\x00D0x%x\x00i%d\x00n%s\x00\nftxt\x00D0x%x\x00i%d\x00n/usr/lib/dyld\x00\n",
		dev, ino, target, dev, ino+99)
	if stale, current := LaunchdExecutableState(currentLsof, target, target); stale || !current {
		t.Fatalf("matching dev/ino = (%v, %v), want (false, true)", stale, current)
	}

	// Different inode at same path: stale.
	staleInoLsof := fmt.Sprintf("p4321\x00\nftxt\x00D0x%x\x00i%d\x00n%s\x00\n", dev, ino+1, target)
	if stale, current := LaunchdExecutableState(staleInoLsof, target, target); !stale || current {
		t.Fatalf("different inode = (%v, %v), want (true, false)", stale, current)
	}

	// Deleted suffix: stale.
	deletedLsof := fmt.Sprintf("p4321\x00\nftxt\x00D0x%x\x00i%d\x00n%s (deleted)\x00\n", dev, ino+1, target)
	if stale, current := LaunchdExecutableState(deletedLsof, target, target); !stale || current {
		t.Fatalf("deleted txt = (%v, %v), want (true, false)", stale, current)
	}

	// Unlinked executable without path name in lsof (still has txt dev/ino != target, launchd program is target): stale.
	unlinkedNoName := fmt.Sprintf("p4321\x00\nftxt\x00D0x%x\x00i%d\x00\n", dev, ino+1)
	if stale, current := LaunchdExecutableState(unlinkedNoName, target, target); !stale || current {
		t.Fatalf("unlinked unnamed txt = (%v, %v), want (true, false)", stale, current)
	}

	// Custom wrapper program with different txt: inconclusive.
	if stale, current := LaunchdExecutableState(unlinkedNoName, target, "/usr/local/bin/custom-wrapper"); stale || current {
		t.Fatalf("custom wrapper = (%v, %v), want (false, false)", stale, current)
	}

	// Empty output: inconclusive.
	if stale, current := LaunchdExecutableState("", target, target); stale || current {
		t.Fatalf("empty lsof = (%v, %v), want (false, false)", stale, current)
	}
}
