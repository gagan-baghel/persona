// Package selfprofile lets a Persona process record where its CPU goes when someone on its own machine asks
// (docs/operations/profiling.md). It is off unless the process's environment names an absolute directory in
// PERSONA_PROFILE_DIR. Then the process looks in that directory every pollEvery for a file named "start": while the file
// is there (at most maxProfile) it records a CPU profile, and when the file goes or the limit passes it writes the CPU
// profile, a heap profile and its goroutines' stacks next to it, named <role>-<pid>-<UTC time>.*. To record again, put
// a new "start" there (a file left in place records once). Nothing listens on a port, and the files hold function
// names, source paths and counts, no data the process handles.
//
//persona:layer library
package selfprofile

import (
	"log"
	"os"
	"path/filepath"
	"runtime/pprof"
	"strconv"
	"strings"
	"time"
)

// EnvDir is the environment variable that turns profiling on: the absolute directory to look in and write to.
const EnvDir = "PERSONA_PROFILE_DIR"

const (
	startFile  = "start"
	pollEvery  = 5 * time.Second
	maxProfile = 10 * time.Minute
)

// Start looks for "start" in the directory EnvDir names, if the environment names one; role says which process this
// is in the files' names ("hub", "assistant", "node"). Without EnvDir it does nothing at all.
func Start(role string) {
	dir := os.Getenv(EnvDir)
	if dir == "" {
		return
	}
	if !filepath.IsAbs(dir) {
		log.Printf("selfprofile: %s is not an absolute directory; not profiling", EnvDir)
		return
	}
	w := &watcher{dir: dir, name: fileName(role, os.Getpid()), now: time.Now}
	log.Printf("selfprofile: put a file named %q in %s to record a CPU profile (docs/operations/profiling.md)", startFile, dir)
	go func() {
		t := time.NewTicker(pollEvery)
		defer t.Stop()
		for range t.C {
			w.step()
		}
	}()
}

// watcher is one process's look at the directory: the profile it is recording, if any.
type watcher struct {
	dir   string
	name  string
	now   func() time.Time
	cpu   *os.File  // the CPU profile being recorded; nil when none is
	began time.Time // when it began
	base  string    // its files' path without the extension
	used  time.Time // the modification time of the "start" file the last profile was recorded for
}

// step begins a profile for a new "start" file, or ends the one being recorded when the file is gone or maxProfile
// has passed.
func (w *watcher) step() {
	st, err := os.Stat(filepath.Join(w.dir, startFile))
	asked := err == nil
	switch {
	case w.cpu == nil && asked && !st.ModTime().Equal(w.used):
		w.begin(st.ModTime())
	case w.cpu != nil && (!asked || w.now().Sub(w.began) >= maxProfile):
		w.end()
	}
	if !asked {
		w.used = time.Time{}
	}
}

func (w *watcher) begin(asked time.Time) {
	w.used = asked
	base := filepath.Join(w.dir, w.name+"-"+w.now().UTC().Format("20060102T150405Z"))
	f, err := os.OpenFile(base+".cpu.pprof", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		log.Printf("selfprofile: %v", err)
		return
	}
	if err := pprof.StartCPUProfile(f); err != nil { // another CPU profile is running (a test binary's -cpuprofile)
		log.Printf("selfprofile: %v", err)
		_ = f.Close()
		_ = os.Remove(f.Name())
		return
	}
	w.cpu, w.began, w.base = f, w.now(), base
	log.Printf("selfprofile: recording %s (remove %q to stop; at most %v)", f.Name(), startFile, maxProfile)
}

func (w *watcher) end() {
	pprof.StopCPUProfile()
	_ = w.cpu.Close()
	w.cpu = nil
	write(w.base+".heap.pprof", "heap", 0)
	write(w.base+".goroutines.txt", "goroutine", 1) // stacks only: debug=2 would print argument words
	log.Printf("selfprofile: wrote %s.cpu.pprof, .heap.pprof and .goroutines.txt (%v)", w.base,
		w.now().Sub(w.began).Round(time.Second))
}

// write saves the named runtime profile at path, readable by the user alone.
func write(path, profile string, debug int) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		log.Printf("selfprofile: %v", err)
		return
	}
	defer f.Close()
	if err := pprof.Lookup(profile).WriteTo(f, debug); err != nil {
		log.Printf("selfprofile: %s: %v", path, err)
	}
}

// fileName is role and pid as the files start: role kept to lower-case letters, digits and dashes.
func fileName(role string, pid int) string {
	role = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return '_'
	}, strings.ToLower(role))
	if role == "" {
		role = "process"
	}
	return role + "-" + strconv.Itoa(pid)
}
