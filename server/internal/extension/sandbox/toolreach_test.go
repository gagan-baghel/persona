package sandbox

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// elfSpec is what a test ELF file says about its loading: the interpreter (PT_INTERP), the libraries it needs
// (DT_NEEDED) and where to look for them (DT_RPATH, DT_RUNPATH).
type elfSpec struct {
	interp         string
	needed         []string
	rpath, runpath string
}

// writeELF writes a minimal 64-bit little-endian ELF file at path with what spec says: a PT_INTERP program header when
// it has an interpreter, and .dynstr / .dynamic sections (what debug/elf reads DT_NEEDED and the search paths from).
func writeELF(t *testing.T, path string, spec elfSpec) {
	t.Helper()
	le := binary.LittleEndian
	const ehsize, phsize, shsize = 64, 56, 64
	phnum := 0
	if spec.interp != "" {
		phnum = 1
	}
	interp := []byte(spec.interp + "\x00")
	dynstr := []byte{0}
	str := func(s string) uint64 {
		off := uint64(len(dynstr))
		dynstr = append(append(dynstr, s...), 0)
		return off
	}
	var dynamic bytes.Buffer
	entry := func(tag elf.DynTag, val uint64) {
		_ = binary.Write(&dynamic, le, uint64(tag))
		_ = binary.Write(&dynamic, le, val)
	}
	for _, n := range spec.needed {
		entry(elf.DT_NEEDED, str(n))
	}
	if spec.rpath != "" {
		entry(elf.DT_RPATH, str(spec.rpath))
	}
	if spec.runpath != "" {
		entry(elf.DT_RUNPATH, str(spec.runpath))
	}
	entry(elf.DT_NULL, 0)
	shstr := []byte("\x00.dynstr\x00.dynamic\x00.shstrtab\x00")
	interpOff := uint64(ehsize + phnum*phsize)
	dynstrOff := interpOff + uint64(len(interp))
	dynamicOff := (dynstrOff + uint64(len(dynstr)) + 7) &^ 7
	shstrOff := dynamicOff + uint64(dynamic.Len())
	shOff := (shstrOff + uint64(len(shstr)) + 7) &^ 7

	var b bytes.Buffer
	ident := [16]byte{0x7f, 'E', 'L', 'F', byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), byte(elf.EV_CURRENT)}
	b.Write(ident[:])
	_ = binary.Write(&b, le, uint16(elf.ET_DYN))
	_ = binary.Write(&b, le, uint16(elf.EM_X86_64))
	_ = binary.Write(&b, le, uint32(elf.EV_CURRENT))
	_ = binary.Write(&b, le, uint64(0))      // entry
	_ = binary.Write(&b, le, uint64(ehsize)) // phoff
	_ = binary.Write(&b, le, shOff)
	_ = binary.Write(&b, le, uint32(0)) // flags
	for _, v := range []uint16{ehsize, phsize, uint16(phnum), shsize, 4, 3} {
		_ = binary.Write(&b, le, v)
	}
	if phnum == 1 {
		_ = binary.Write(&b, le, uint32(elf.PT_INTERP))
		_ = binary.Write(&b, le, uint32(elf.PF_R))
		for _, v := range []uint64{interpOff, 0, 0, uint64(len(interp)), uint64(len(interp)), 1} {
			_ = binary.Write(&b, le, v)
		}
	}
	b.Write(interp)
	b.Write(dynstr)
	b.Write(make([]byte, dynamicOff-uint64(b.Len())))
	b.Write(dynamic.Bytes())
	b.Write(shstr)
	b.Write(make([]byte, shOff-uint64(b.Len())))
	section := func(name, typ uint32, off, size uint64, link uint32, entsize uint64) {
		_ = binary.Write(&b, le, name)
		_ = binary.Write(&b, le, typ)
		for _, v := range []uint64{0, 0, off, size} { // flags, addr
			_ = binary.Write(&b, le, v)
		}
		_ = binary.Write(&b, le, link)
		_ = binary.Write(&b, le, uint32(0))
		_ = binary.Write(&b, le, uint64(1))
		_ = binary.Write(&b, le, entsize)
	}
	section(0, uint32(elf.SHT_NULL), 0, 0, 0, 0)
	section(1, uint32(elf.SHT_STRTAB), dynstrOff, uint64(len(dynstr)), 0, 0)
	section(9, uint32(elf.SHT_DYNAMIC), dynamicOff, uint64(dynamic.Len()), 1, 16)
	section(18, uint32(elf.SHT_STRTAB), shstrOff, uint64(len(shstr)), 0, 0)
	writeRooted(t, path, b.Bytes(), 0o755)
}

func writeRooted(t *testing.T, path string, body []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, mode); err != nil {
		t.Fatal(err)
	}
}

func symlinkRooted(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// toolRoot is a Linux machine under a temporary directory, as #31218 found one: merged-usr (bin -> usr/bin, lib ->
// usr/lib), a glibc loader and libc, opt -> data where data is a data disk, and Homebrew on Linux under
// /home/linuxbrew with its own loader and libraries; /usr/local/bin/node links to Homebrew's node.
func toolRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	at := func(p string) string { return filepath.Join(root, p) }
	for _, d := range []string{"usr/bin", "usr/lib", "lib64", "etc", "data/node/bin"} {
		if err := os.MkdirAll(at(d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	symlinkRooted(t, "usr/bin", at("bin"))
	symlinkRooted(t, "usr/lib", at("lib"))
	symlinkRooted(t, "data", at("opt"))
	writeELF(t, at("usr/lib/ld-linux.so.2"), elfSpec{})
	symlinkRooted(t, "/usr/lib/ld-linux.so.2", at("lib64/ld-linux.so.2"))
	writeELF(t, at("usr/lib/libc.so.6"), elfSpec{interp: "/lib64/ld-linux.so.2"})
	system := elfSpec{interp: "/lib64/ld-linux.so.2", needed: []string{"libc.so.6"}}
	writeELF(t, at("usr/bin/sh"), system)
	writeELF(t, at("usr/bin/node"), system)
	writeELF(t, at("data/node/bin/node"), system)
	brew := "home/linuxbrew/.linuxbrew"
	writeELF(t, at(brew+"/lib/ld.so"), elfSpec{})
	writeELF(t, at(brew+"/lib/libstdc++.so.6"), elfSpec{})
	writeELF(t, at(brew+"/Cellar/node/24.0.0/bin/node"), elfSpec{interp: "/" + brew + "/lib/ld.so",
		needed: []string{"libstdc++.so.6", "libc.so.6"}, rpath: "/" + brew + "/lib"})
	symlinkRooted(t, "/"+brew+"/Cellar/node/24.0.0/bin/node", at("usr/local/bin/node"))
	return root
}

func unreachable(t *testing.T, err error, path, why string) {
	t.Helper()
	u, ok := errors.AsType[*ToolUnreachableError](err)
	if !ok || u.Path() != path || u.missing != (why == "missing") {
		t.Fatalf("want %s %s, got %v", path, why, err)
	}
}

// TestToolReachableFollowsTheLoadChain (#31218): a machine program is reusable in the Linux sandbox only when it, its
// interpreter and its libraries are under the system directories the sandbox binds, every symbolic link on the way
// included, and the library the loader picks first on the machine is one the sandbox shows.
func TestToolReachableFollowsTheLoadChain(t *testing.T) {
	root := toolRoot(t)
	bound, skipped := boundSystemDirs(root)
	if slices.Contains(bound, "/opt") || len(skipped) != 1 {
		t.Fatalf("opt -> data should be left out: %v %v", bound, skipped)
	}
	check := func(p string) error { return toolReachable(root, bound, p) }
	// A system program, and one reached through merged-usr's /bin -> usr/bin.
	for _, ok := range []string{"/usr/bin/node", "/bin/sh"} {
		if err := check(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	// Outside the system directories: what EvalSymlinks gives for /opt/node/bin/node with opt -> data, and the same
	// program by its name under the symlinked /opt (#31217 leaves it unbound).
	unreachable(t, check("/data/node/bin/node"), "/data/node/bin/node", "outside")
	unreachable(t, check("/opt/node/bin/node"), "/opt/node/bin/node", "outside")
	// A link in a system directory to Homebrew's node under /home.
	unreachable(t, check("/usr/local/bin/node"), "/usr/local/bin/node", "outside")
	// Homebrew's node under a system directory still loads through Homebrew's loader.
	brew := "/home/linuxbrew/.linuxbrew"
	writeRooted(t, filepath.Join(root, "usr/local/brewnode"), mustRead(t, filepath.Join(root, brew, "Cellar/node/24.0.0/bin/node")), 0o755)
	unreachable(t, check("/usr/local/brewnode"), brew+"/lib/ld.so", "outside")
	// Gone.
	unreachable(t, check("/usr/bin/nope"), "/usr/bin/nope", "missing")
	// Not absolute (the sandbox cannot place it).
	unreachable(t, check("usr/bin/node"), "usr/bin/node", "outside")
}

// TestToolReachableLibraries (#31218): DT_RPATH before the default directories (the first match is what loads), DT_RUNPATH
// with $ORIGIN, directories /etc/ld.so.conf includes, and a library found nowhere (left to the version check).
func TestToolReachableLibraries(t *testing.T) {
	root := toolRoot(t)
	at := func(p string) string { return filepath.Join(root, p) }
	bound, _ := boundSystemDirs(root)
	check := func(p string) error { return toolReachable(root, bound, p) }
	sys := "/lib64/ld-linux.so.2"
	// DT_RPATH names a data-disk directory that has the library, though /usr/lib has one too: the loader takes the first.
	writeELF(t, at("data/lib/libz.so.1"), elfSpec{})
	writeELF(t, at("usr/lib/libz.so.1"), elfSpec{})
	writeELF(t, at("usr/bin/rp"), elfSpec{interp: sys, needed: []string{"libz.so.1"}, rpath: "/data/lib"})
	unreachable(t, check("/usr/bin/rp"), "/data/lib/libz.so.1", "outside")
	// DT_RUNPATH wins over DT_RPATH, which then does not count.
	writeELF(t, at("usr/bin/rn"), elfSpec{interp: sys, needed: []string{"libz.so.1"}, rpath: "/data/lib", runpath: "/usr/lib"})
	if err := check("/usr/bin/rn"); err != nil {
		t.Error(err)
	}
	// An RPATH directory without the library is skipped.
	writeELF(t, at("usr/bin/rq"), elfSpec{interp: sys, needed: []string{"libc.so.6"}, rpath: "/data/lib"})
	if err := check("/usr/bin/rq"); err != nil {
		t.Error(err)
	}
	// $ORIGIN, as a relocatable tarball under /usr/local/lib uses it; and its library's own needs.
	writeELF(t, at("usr/local/lib/nodejs/lib/libnode.so"), elfSpec{needed: []string{"libc.so.6"}})
	writeELF(t, at("usr/local/lib/nodejs/bin/node"), elfSpec{interp: sys, needed: []string{"libnode.so"}, runpath: "$ORIGIN/../lib"})
	if err := check("/usr/local/lib/nodejs/bin/node"); err != nil {
		t.Error(err)
	}
	// A library whose own DT_NEEDED is found only outside.
	writeELF(t, at("usr/lib/libbad.so"), elfSpec{needed: []string{"libssl.so.3"}, runpath: "/srv/ssl"})
	writeELF(t, at("srv/ssl/libssl.so.3"), elfSpec{})
	writeELF(t, at("usr/bin/nested"), elfSpec{interp: sys, needed: []string{"libbad.so"}})
	unreachable(t, check("/usr/bin/nested"), "/srv/ssl/libssl.so.3", "outside")
	// /etc/ld.so.conf includes a file naming a directory outside the system directories.
	writeRooted(t, at("etc/ld.so.conf"), []byte("# libraries\ninclude /etc/ld.so.conf.d/*.conf\n"), 0o644)
	writeRooted(t, at("etc/ld.so.conf.d/extra.conf"), []byte("/srv/extra\n"), 0o644)
	writeELF(t, at("srv/extra/libextra.so"), elfSpec{})
	writeELF(t, at("usr/bin/extra"), elfSpec{interp: sys, needed: []string{"libextra.so"}})
	unreachable(t, check("/usr/bin/extra"), "/srv/extra/libextra.so", "outside")
	// Found nowhere: the loader on the machine fails as well, which the version check reports.
	writeELF(t, at("usr/bin/lost"), elfSpec{interp: sys, needed: []string{"libnowhere.so"}})
	if err := check("/usr/bin/lost"); err != nil {
		t.Error(err)
	}
}

// TestToolReachableScripts (#31218): a script's #! interpreter is part of its load chain, followed as the kernel does.
func TestToolReachableScripts(t *testing.T) {
	root := toolRoot(t)
	at := func(p string) string { return filepath.Join(root, p) }
	bound, _ := boundSystemDirs(root)
	check := func(p string) error { return toolReachable(root, bound, p) }
	writeRooted(t, at("usr/bin/ok"), []byte("#!/bin/sh -e\necho v1.0.0\n"), 0o755)
	writeRooted(t, at("usr/bin/env-node"), []byte("#!/usr/bin/env node\n"), 0o755)
	writeELF(t, at("usr/bin/env"), elfSpec{interp: "/lib64/ld-linux.so.2", needed: []string{"libc.so.6"}})
	for _, ok := range []string{"/usr/bin/ok", "/usr/bin/env-node"} {
		if err := check(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	writeRooted(t, at("usr/bin/py"), []byte("#!/data/python/bin/python3\nprint('v1.0.0')\n"), 0o755)
	writeELF(t, at("data/python/bin/python3"), elfSpec{interp: "/lib64/ld-linux.so.2"})
	unreachable(t, check("/usr/bin/py"), "/data/python/bin/python3", "outside")
	// A wrapper in a system directory around Homebrew's node.
	writeRooted(t, at("usr/bin/wrapped"), []byte("#!/usr/local/bin/node\n"), 0o755)
	unreachable(t, check("/usr/bin/wrapped"), "/usr/local/bin/node", "outside")
	// Interpreters that loop end, refused.
	writeRooted(t, at("usr/bin/a"), []byte("#!/usr/bin/b\n"), 0o755)
	writeRooted(t, at("usr/bin/b"), []byte("#!/usr/bin/c\n"), 0o755)
	writeRooted(t, at("usr/bin/c"), []byte("#!/usr/bin/d\n"), 0o755)
	writeRooted(t, at("usr/bin/d"), []byte("#!/usr/bin/e\n"), 0o755)
	writeRooted(t, at("usr/bin/e"), []byte("#!/usr/bin/f\n"), 0o755)
	writeRooted(t, at("usr/bin/f"), []byte("#!/bin/sh\n"), 0o755)
	if err := check("/usr/bin/a"); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Errorf("five interpreters deep: %v", err)
	}
	// A link loop.
	symlinkRooted(t, "/usr/bin/loop2", at("usr/bin/loop1"))
	symlinkRooted(t, "/usr/bin/loop1", at("usr/bin/loop2"))
	if err := check("/usr/bin/loop1"); err == nil {
		t.Error("a link loop passed")
	}
}

// TestToolCheckArgsUseTheStartMounts (#31218): the version check of a machine program runs under the system mounts a
// start makes, with the tools directory and nothing of the hub's (no home, no package, no data).
func TestToolCheckArgsUseTheStartMounts(t *testing.T) {
	args := ToolCheckArgs("/x/tools/ext", "/usr/bin/node", []string{"--version"})
	mounts := strings.Join(systemMounts(), "\x00")
	if !strings.Contains(strings.Join(args, "\x00"), mounts) {
		t.Fatalf("not the start's mounts: %q", args)
	}
	sep := slices.Index(args, "--")
	if sep < 0 || !slices.Equal(args[sep+1:], []string{"/usr/bin/node", "--version"}) {
		t.Fatalf("program: %q", args)
	}
	if !slices.Contains(args[:sep], "/x/tools/ext") || slices.Contains(args, "--bind") {
		t.Fatalf("mounts: %q", args)
	}
	setup := strings.Join(linuxSetup(Plan{Pkg: "/x/pkg", Data: "/x/data", Run: "/x/run", Self: "/usr/local/bin/personad"}), "\x00")
	if !strings.Contains(setup, mounts) {
		t.Fatalf("a start no longer makes the same system mounts: %q", setup)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
