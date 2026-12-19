package updateprogram

import (
	"bytes"
	"context"
	"encoding/xml"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/compat"
)

// ResolvePath is p with symlinks resolved, or just cleaned when it does not exist.
func ResolvePath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// HomePath is p with a leading ~ standing for home (a launchd job's program, as the setup scripts read it).
func HomePath(p, home string) string {
	if home != "" && (p == "~" || strings.HasPrefix(p, "~/")) {
		return filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	return p
}

type plistNode struct {
	XMLName xml.Name
	Text    string      `xml:",chardata"`
	Nodes   []plistNode `xml:",any"`
}

// PlistJob is what a launchd property list runs: Args[0] is the program and the rest its arguments, and Disabled
// says launchd leaves the job unloaded. Fields stay unexported so the application package adds no exported record;
// the root setup and node-sync adapters read them through accessors.
type PlistJob struct {
	label     string
	args      []string
	disabled  bool
	stateRoot string
}

func (j PlistJob) Label() string     { return j.label }
func (j PlistJob) Args() []string    { return j.args }
func (j PlistJob) Disabled() bool    { return j.disabled }
func (j PlistJob) StateRoot() string { return j.stateRoot }

// ParseLaunchdJob reads an XML property list's job. launchd runs Program when there is one, with ProgramArguments as
// its argv (ProgramArguments[0] is only the name it is given), else ProgramArguments[0].
func ParseLaunchdJob(b []byte) (job PlistJob, ok bool) {
	var root plistNode
	if err := xml.Unmarshal(b, &root); err != nil || root.XMLName.Local != "plist" || len(root.Nodes) == 0 || root.Nodes[0].XMLName.Local != "dict" {
		return PlistJob{}, false
	}
	var program string
	kv := root.Nodes[0].Nodes
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i].XMLName.Local != "key" {
			return PlistJob{}, false
		}
		v := kv[i+1]
		switch strings.TrimSpace(kv[i].Text) {
		case "Label":
			job.label = strings.TrimSpace(v.Text)
		case "Program":
			program = strings.TrimSpace(v.Text)
		case "ProgramArguments":
			for _, a := range v.Nodes {
				job.args = append(job.args, a.Text)
			}
		case "Disabled":
			job.disabled = v.XMLName.Local == "true"
		case "EnvironmentVariables":
			current, legacy := compat.EnvNames("PERSONA_HOME")
			for i := 0; i+1 < len(v.Nodes); i += 2 {
				switch v.Nodes[i].Text {
				case current:
					job.stateRoot = v.Nodes[i+1].Text
				case legacy:
					if job.stateRoot == "" {
						job.stateRoot = v.Nodes[i+1].Text
					}
				}
			}
		}
	}
	if program != "" {
		if len(job.args) == 0 {
			job.args = []string{program}
		} else {
			job.args[0] = program
		}
	}
	return job, true
}

// ReadLaunchdJob reads a launchd property list file: XML, or binary turned into XML by plutil (on a Mac).
func ReadLaunchdJob(file string) (PlistJob, bool) {
	b, err := os.ReadFile(file)
	if err != nil {
		return PlistJob{}, false
	}
	if bytes.HasPrefix(b, []byte("bplist")) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if b, err = exec.CommandContext(ctx, "plutil", "-convert", "xml1", "-o", "-", file).Output(); err != nil {
			return PlistJob{}, false
		}
	}
	return ParseLaunchdJob(b)
}

// SortedKeys returns a map's keys in lexicographic order.
func SortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
