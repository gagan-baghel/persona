package extmgr

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/extension"
)

// Programs in a skill (docs/extensions/extensions.md "Programs in a skill", #16265): a package skill may carry
// programs, one build per platform. The assistant's computer gets the skill with only its own platform's build, at
// extension.SkillProgramFile in the skill, on the same assistant.prepare path as the skill's scripts. Its digest goes
// first, and its files only after the node said it lacks them (plugins.skills_need), so a build of a few megabytes
// crosses the network once per version and platform, not with every message.

// programSkillKey names one program skill's build: the extension's id and version, the platform and the skill's id.
type programSkillKey struct {
	extension, version, platform, skill string
}

// programSkillBuild is what the hub knows of a program skill's build without keeping its files: its digest and size,
// and the package it was read from (source and epoch, as nodePackage checks them).
type programSkillBuild struct {
	digest string
	size   int
	source *extension.Manifest
	epoch  uint64
}

// programSkills caches programSkillBuild by programSkillKey, so a message does not read the builds again.
type programSkills struct {
	mu     sync.Mutex
	builds map[programSkillKey]programSkillBuild
}

// skillNeeded marks in skillsSent a skill the machine said it lacks (plugins.skills_need): its files go next time.
type skillNeeded struct{}

// skillPlatform is the platform of machine id as the program builds are named ("linux-amd64"); "" when the hub does
// not know it (no such machine, or it has not said).
func (h *Manager) skillPlatform(id string) string {
	m := h.machineByID(id)
	if m == nil {
		return ""
	}
	m.mu.Lock()
	goos, goarch := m.info.OS, m.info.Arch
	m.mu.Unlock()
	if goos == "" || goarch == "" {
		return ""
	}
	return strings.ToLower(goos + "-" + goarch)
}

// programSkillFiles reads skill s of p as a computer of platform gets it: the files of its directory except every
// program build (any platform's), then this platform's builds at their places in bin/. false when a program has no
// build for platform.
func programSkillFiles(p *extension.Extension, s extension.SkillItem, platform string) (map[string][]byte, int, bool, error) {
	builds, ok := s.ProgramsFor(platform)
	if !ok {
		return nil, 0, false, nil
	}
	root := filepath.Join(p.Dir, filepath.FromSlash(s.Dir))
	skip := map[string]bool{}
	for _, path := range s.ProgramPaths() {
		skip[filepath.Join(p.Dir, filepath.FromSlash(path))] = true
	}
	files := map[string][]byte{}
	total := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() || skip[path] {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		total += len(b)
		rel, _ := filepath.Rel(root, path)
		files[filepath.ToSlash(rel)] = b
		return nil
	})
	if err != nil {
		return nil, 0, true, err
	}
	names := make([]string, 0, len(builds))
	for name := range builds {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		path := filepath.Join(p.Dir, filepath.FromSlash(builds[name]))
		if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() {
			return nil, 0, true, fmt.Errorf("program %s: %s is not a file of the package", name, builds[name])
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, 0, true, err
		}
		at := extension.SkillProgramFile(name, platform)
		if old, ok := files[at]; ok {
			total -= len(old) // the program's build takes its place
		}
		total += len(b)
		files[at] = b
	}
	return files, total, true, nil
}

// programSkill is skill s of p for platform as plugins.assistant lists it, without its files: the digest and size
// from the cache when the same package was read for this platform before. false when it has no build for platform.
func (ps *extensions) programSkill(p *extension.Extension, s extension.SkillItem, platform string) (programSkillBuild, bool, error) {
	key := programSkillKey{p.Record.ID, p.Record.Version, platform, s.ID}
	epoch, current := ps.nodePackageEpoch(p)
	ps.programSkills.mu.Lock()
	b, ok := ps.programSkills.builds[key]
	ps.programSkills.mu.Unlock()
	if ok && current && b.source == p.Full && b.epoch == epoch {
		return b, true, nil
	}
	files, size, ok, err := programSkillFiles(p, s, platform)
	if !ok || err != nil {
		return programSkillBuild{}, ok, err
	}
	b = programSkillBuild{digest: assistantskills.ProgramSkillDigest(files), size: size, source: p.Full, epoch: epoch}
	if current {
		ps.programSkills.mu.Lock()
		if ps.programSkills.builds == nil {
			ps.programSkills.builds = map[programSkillKey]programSkillBuild{}
		}
		ps.programSkills.builds[key] = b
		ps.programSkills.mu.Unlock()
	}
	return b, true, nil
}

// programFilesLoader reads skill s of p again for platform when the machine needs its files, holding them to digest:
// nil and logged when they cannot be read or the package changed since (their digest then is not the one listed).
func (ps *extensions) programFilesLoader(p *extension.Extension, s extension.SkillItem, platform, digest string) func() map[string][]byte {
	return func() map[string][]byte {
		key := "programs/" + p.Record.ID + "/" + s.Dir + "/" + platform + "/files"
		files, _, ok, err := programSkillFiles(p, s, platform)
		if !ok || err != nil {
			ps.dataLog(key, fmt.Sprintf("plugin %s: skill %s: files not sent (%v)", p.Record.ID, s.ID, err))
			return nil
		}
		if d := assistantskills.ProgramSkillDigest(files); d != digest {
			ps.dataLog(key, fmt.Sprintf("plugin %s: skill %s: changed while being sent (%s, now %s)", p.Record.ID, s.ID, digest, d))
			return nil
		}
		ps.dataLogged.Delete(key)
		return files
	}
}
