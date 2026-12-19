package archguard

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// The locator guard must really catch planted lookup surfaces and must not flag the narrow typed getters the seam
// already uses. The positive cases parse a planted declaration; the negative cases are the shapes allowed today.
func TestPlantedSeamLocator(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
		want []string
	}{
		{
			name: "get service method",
			src: `package seam
type Kernel struct{}
func (k Kernel) GetService(name string) any { return nil }
`,
			want: []string{"GetService"},
		},
		{
			name: "lookup service by name",
			src: `package seam
type Registry struct{}
func (r *Registry) LookupService(name string) any { return nil }
`,
			want: []string{"LookupService"},
		},
		{
			name: "resolve generic",
			src: `package seam
type locator interface { Resolve(name string) any }
`,
			want: []string{"Resolve"},
		},
		{
			name: "find service by key",
			src: `package seam
func FindServiceByKey(key any) any { return nil }
`,
			want: []string{"FindServiceByKey"},
		},
		{
			name: "interface get provider",
			src: `package seam
type ServiceProvider interface { GetProvider() any }
`,
			want: []string{"GetProvider"},
		},
		{
			name: "two sites one file",
			src: `package seam
type K struct{}
func (K) GetSvc(string) any { return nil }
func (K) ResolveService(string) any { return nil }
`,
			want: []string{"GetSvc", "ResolveService"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sites, err := seamLocatorSites("internal/assistant/kernel/seam/planted.go", []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			if len(sites) != len(tc.want) {
				var got []string
				for _, s := range sites {
					got = append(got, s.name)
				}
				t.Fatalf("sites = %v, want %v", got, tc.want)
			}
			for i, want := range tc.want {
				if sites[i].name != want {
					t.Fatalf("site %d = %q, want %q", i, sites[i].name, want)
				}
				if sites[i].line <= 0 {
					t.Fatalf("site %q has no line", want)
				}
			}
		})
	}
}

// The narrow typed surfaces the seam and its ports already have are not locators: they return one declared value
// (RunTool, JobStore, Full) or are the registry's own lifecycle methods. The matcher must leave them.
func TestSeamLocatorAllowsTypedPorts(t *testing.T) {
	allowed := []string{
		"RunTool", "JobStore", "JobReady", "JobRoute", "JobSignal", "JobLink",
		"Full", "BodyError", "Registry", "NewRegistry", "Register", "Seal",
		"Tools", "Loops", "Answer", "Event", "Install", "NewTool", "NewLoopName",
	}
	for _, name := range allowed {
		if seamLocatorName.MatchString(name) {
			t.Errorf("%s is a narrow typed port but the locator matcher flags it", name)
		}
	}
	// The bare Resolve verb is the generic lookup word the task names, so it stays banned even without a noun.
	if !seamLocatorName.MatchString("Resolve") {
		t.Error("Resolve must match the locator rule")
	}
}

// Comments and string literals naming a locator are not declarations and must not produce a site.
func TestSeamLocatorIgnoresCommentsAndStrings(t *testing.T) {
	src := []byte(`package seam
// GetService and LookupService are mentioned here.
var note = "ResolveService(\"x\") is in a string"
func RunTool(ctx context.Context, name string) (string, bool, error) { return "", false, nil }
`)
	sites, err := seamLocatorSites("planted.go", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(sites) != 0 {
		t.Fatalf("comments/strings produced sites: %+v", sites)
	}
}

// The real seam package and the root registry entry currently carry no locator, so the guard passes on the tree.
func TestSeamLocatorGuardPassesOnTree(t *testing.T) {
	var lines []string
	for _, path := range seamLocatorFiles(t) {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		sites, err := seamLocatorSites(path, src)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range sites {
			lines = append(lines, s.file+":"+strconv.Itoa(s.line)+" "+s.name)
		}
	}
	if len(lines) != 0 {
		t.Fatalf("the tree already has locator sites: %s", strings.Join(lines, "; "))
	}
}
