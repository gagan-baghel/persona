package sandbox

import (
	"bufio"
	"bytes"
	"debug/elf"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// A machine's own copy of an extension's command-line program (manifest.tools) is reused only when the Linux sandbox
// can run it (#31218). The sandbox shows only the system directories it binds (boundSystemDirs), so the program, and
// everything the kernel and the dynamic loader read to start it, must be there: a script's #! interpreter, an ELF
// program's interpreter (PT_INTERP) and the libraries it needs (DT_NEEDED, found through DT_RPATH / DT_RUNPATH, with
// $ORIGIN, and the loader's own directories). ToolReachable checks those paths without starting anything; ToolCheckArgs
// then runs the program's version check under the same mounts, which covers what a path walk cannot see (a wrapper that
// looks its interpreter up on PATH, a library only ld.so.cache knows).

// ToolUnreachableError says which path of a program's load chain the Linux sandbox does not show.
type ToolUnreachableError struct {
	// path is the program, interpreter or library the sandbox cannot see (as the chain names it).
	path string
	// missing: not on the machine either; otherwise it is not under a system directory the sandbox binds.
	missing bool
}

func (e *ToolUnreachableError) Error() string {
	if e.missing {
		return e.path + " does not exist"
	}
	return e.path + " is outside the system directories the sandbox shows"
}

// Path is the program, interpreter or library of the load chain the sandbox cannot see.
func (e *ToolUnreachableError) Path() string { return e.path }

// ToolReachable is nil when the Linux sandbox on this machine shows the program at path and its whole load chain, else
// a *ToolUnreachableError naming the first path it does not.
func ToolReachable(path string) error { return toolReachable("/", sandboxSystemDirs(), path) }

// toolReachable is ToolReachable for the machine whose root directory is root, with bound the system directories its
// sandbox binds. Paths are as the sandbox sees them (absolute, from the root).
func toolReachable(root string, bound []string, path string) error {
	c := &loadChain{root: root, bound: bound, seen: map[string]bool{}, libDirs: defaultLibDirs(root)}
	return c.program(path, 0)
}

// mostShebangs is how deep the kernel follows #! interpreters (BINPRM_MAX_RECURSION).
const mostShebangs = 4

type loadChain struct {
	root    string
	bound   []string
	seen    map[string]bool
	libDirs []string // the loader's default directories, then /etc/ld.so.conf's
	exe     []string // the program's DT_RPATH, which also applies to its libraries when they have no DT_RUNPATH
}

// resolve follows path as the sandbox would: every step of it, through every symbolic link, must stay under a bound
// system directory. The answer is the real path (no link left in it).
func (c *loadChain) resolve(path string) (string, error) {
	cur := filepath.Clean(path)
	for hop := 0; hop <= 40; hop++ {
		if !filepath.IsAbs(cur) || !c.under(cur) {
			return "", &ToolUnreachableError{path: path}
		}
		parts := strings.Split(strings.TrimPrefix(cur, "/"), "/")
		link, prefix := -1, "/"
		for i, part := range parts {
			prefix = filepath.Join(prefix, part)
			fi, err := os.Lstat(filepath.Join(c.root, prefix))
			if err != nil {
				return "", &ToolUnreachableError{path: path, missing: true}
			}
			if fi.Mode()&os.ModeSymlink != 0 {
				link = i
				break
			}
		}
		if link < 0 {
			return cur, nil
		}
		target, err := os.Readlink(filepath.Join(c.root, prefix))
		if err != nil {
			return "", &ToolUnreachableError{path: path, missing: true}
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(prefix), target)
		}
		cur = filepath.Join(append([]string{target}, parts[link+1:]...)...)
	}
	return "", &ToolUnreachableError{path: path} // a loop: nothing the sandbox can open either
}

func (c *loadChain) under(p string) bool {
	return slices.ContainsFunc(c.bound, func(d string) bool { return p == d || strings.HasPrefix(p, d+"/") })
}

// program checks an executable: a script's interpreter, or an ELF program's interpreter and libraries.
func (c *loadChain) program(path string, depth int) error {
	real, err := c.resolve(path)
	if err != nil {
		return err
	}
	if c.seen[real] {
		return nil
	}
	c.seen[real] = true
	f, err := os.Open(filepath.Join(c.root, real))
	if err != nil {
		return &ToolUnreachableError{path: path, missing: true}
	}
	head := make([]byte, 256)
	n, _ := io.ReadFull(f, head)
	f.Close()
	head = head[:n]
	if interp, ok := shebang(head); ok {
		if depth >= mostShebangs {
			return fmt.Errorf("%s: too many #! interpreters", path)
		}
		return c.program(interp, depth+1)
	}
	if bytes.HasPrefix(head, []byte(elf.ELFMAG)) {
		return c.elf(real, true)
	}
	return nil // neither: the kernel cannot run it here or in the sandbox, which the version check finds out
}

// shebang is the interpreter a script's first line names.
func shebang(head []byte) (string, bool) {
	rest, ok := bytes.CutPrefix(head, []byte("#!"))
	if !ok {
		return "", false
	}
	if i := bytes.IndexByte(rest, '\n'); i >= 0 {
		rest = rest[:i]
	}
	fields := strings.Fields(string(rest))
	if len(fields) == 0 {
		return "", false
	}
	return fields[0], true
}

// elf checks the ELF file at real: its interpreter, then each library it needs, found the way the loader finds it.
func (c *loadChain) elf(real string, main bool) error {
	f, err := elf.Open(filepath.Join(c.root, real))
	if err != nil {
		return fmt.Errorf("%s: %v", real, err)
	}
	defer f.Close()
	for _, prog := range f.Progs {
		if prog.Type != elf.PT_INTERP {
			continue
		}
		b, err := io.ReadAll(prog.Open())
		if err != nil {
			return fmt.Errorf("%s: %v", real, err)
		}
		interp := strings.TrimRight(string(b), "\x00")
		r, err := c.resolve(interp)
		if err != nil {
			return err
		}
		if !c.seen[r] {
			c.seen[r] = true
			if err := c.elf(r, false); err != nil {
				return err
			}
		}
	}
	rpath, _ := f.DynString(elf.DT_RPATH)
	runpath, _ := f.DynString(elf.DT_RUNPATH)
	needed, err := f.ImportedLibraries()
	if err != nil {
		return fmt.Errorf("%s: %v", real, err)
	}
	origin := filepath.Dir(real)
	var dirs []string
	if len(runpath) == 0 { // DT_RPATH counts only without DT_RUNPATH, the object's own and then the program's
		dirs = append(dirs, searchDirs(rpath, origin)...)
		if !main {
			dirs = append(dirs, c.exe...)
		}
	}
	if main {
		c.exe = searchDirs(rpath, origin)
		if len(runpath) > 0 {
			c.exe = nil
		}
	}
	dirs = append(dirs, searchDirs(runpath, origin)...)
	dirs = append(dirs, c.libDirs...)
	for _, name := range needed {
		if strings.Contains(name, "/") { // a path, not a name to search for
			if err := c.library(name); err != nil {
				return err
			}
			continue
		}
		for _, dir := range dirs {
			candidate := filepath.Join(dir, name)
			if st, err := os.Stat(filepath.Join(c.root, candidate)); err != nil || st.IsDir() {
				continue
			}
			// The first match is what the loader takes on the machine; the sandbox must show that one.
			if err := c.library(candidate); err != nil {
				return err
			}
			break
		}
		// None found: the loader on the machine fails too (or finds it through ld.so.cache alone), and the version
		// check says so.
	}
	return nil
}

func (c *loadChain) library(path string) error {
	r, err := c.resolve(path)
	if err != nil {
		return err
	}
	if c.seen[r] {
		return nil
	}
	c.seen[r] = true
	return c.elf(r, false)
}

// searchDirs are the directories of a DT_RPATH / DT_RUNPATH value, with $ORIGIN replaced by origin; an entry that
// names another token ($LIB, $PLATFORM) or is relative (to the working directory) is left out.
func searchDirs(values []string, origin string) []string {
	var out []string
	for _, v := range values {
		for _, d := range strings.Split(v, ":") {
			d = strings.ReplaceAll(strings.ReplaceAll(d, "${ORIGIN}", origin), "$ORIGIN", origin)
			if d == "" || strings.Contains(d, "$") || !filepath.IsAbs(d) {
				continue
			}
			out = append(out, filepath.Clean(d))
		}
	}
	return out
}

// defaultLibDirs are the directories the loader searches after DT_RUNPATH: the multiarch and plain library
// directories, then those /etc/ld.so.conf lists (its cache is built from them).
func defaultLibDirs(root string) []string {
	arch := map[string]string{"amd64": "x86_64-linux-gnu", "arm64": "aarch64-linux-gnu", "386": "i386-linux-gnu",
		"arm": "arm-linux-gnueabihf", "riscv64": "riscv64-linux-gnu", "ppc64le": "powerpc64le-linux-gnu",
		"s390x": "s390x-linux-gnu", "loong64": "loongarch64-linux-gnu"}[runtime.GOARCH]
	var dirs []string
	if arch != "" {
		dirs = append(dirs, "/lib/"+arch, "/usr/lib/"+arch)
	}
	dirs = append(dirs, "/lib64", "/usr/lib64", "/lib", "/usr/lib")
	seen := map[string]bool{}
	var conf func(path string, depth int)
	conf = func(path string, depth int) {
		if depth > 4 || seen[path] {
			return
		}
		seen[path] = true
		f, err := os.Open(filepath.Join(root, path))
		if err != nil {
			return
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line, _, _ := strings.Cut(sc.Text(), "#")
			line = strings.TrimSpace(line)
			if pattern, ok := strings.CutPrefix(line, "include"); ok && pattern != "" && (pattern[0] == ' ' || pattern[0] == '\t') {
				pattern = strings.TrimSpace(pattern)
				if !filepath.IsAbs(pattern) {
					pattern = filepath.Join(filepath.Dir(path), pattern)
				}
				matches, _ := filepath.Glob(filepath.Join(root, pattern))
				slices.Sort(matches)
				for _, m := range matches {
					rel, err := filepath.Rel(root, m)
					if err == nil {
						conf(filepath.Join("/", rel), depth+1)
					}
				}
				continue
			}
			if filepath.IsAbs(line) && !slices.Contains(dirs, filepath.Clean(line)) {
				dirs = append(dirs, filepath.Clean(line))
			}
		}
	}
	conf("/etc/ld.so.conf", 0)
	return dirs
}

// ToolCheckArgs is bwrap's command line that runs command with args under the mounts a Linux start gives every
// program (systemMounts) plus tools read-only (the directory of the extension's tools, whose bin directories come
// first on PATH): how the hub finds out that a machine's own program runs in the sandbox before it reuses it.
func ToolCheckArgs(tools, command string, args []string) []string {
	a := append([]string{"--die-with-parent"}, systemMounts()...)
	if tools != "" {
		a = append(a, "--ro-bind-try", tools, tools)
	}
	a = append(a, "--setenv", "HOME", "/tmp", "--setenv", "TMPDIR", "/tmp", "--remount-ro", "/", "--chdir", "/tmp", "--", command)
	return append(a, args...)
}
