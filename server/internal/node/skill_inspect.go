package node

import (
	"context"
	"io/fs"

	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/node/localext"
	"github.com/nwverse/persona/server/internal/shellcmd"
)

// The bounded skill inspection core moved to node/localext (W8-1b #33387).
// The thin wrappers below keep the root's white-box tests and callers on the
// old lowercase entry points; the platform-specific root opener stays here.
const skillInspectFileLimit = localext.SkillInspectFileLimit

// The skills.inspect node RPC (#28794). Not bound to a session, so it is answered from the method table
// (node_methods.go), not a case in Node.handleMethod.
func init() { nodeRPC(assistantwire.DeviceSkillInspect, (*Node).inspectSkillRPC) }

// inspectSkillRPC answers the skills.inspect node RPC with inspectSkill.
func (n *Node) inspectSkillRPC(ctx context.Context, in assistantwire.SkillInspectRequest) (assistantwire.SkillInspection, error) {
	return n.inspectSkill(ctx, in), nil
}

func (n *Node) inspectSkill(ctx context.Context, in assistantwire.SkillInspectRequest) assistantwire.SkillInspection {
	out := assistantwire.SkillInspection{Status: assistantwire.SkillInspectNotFound, Files: []assistantwire.SkillInspectFile{}}
	if !assistantwire.ValidSkillInspectFile(in.File) {
		return out
	}
	switch in.Scope {
	case assistantwire.SkillInspectShared:
		source, embedded, dir := assistantskills.LocateSharedSkill(assistantskills.UserDir(), n.skillSelection(in.Cwd), in.Name)
		out.Source = source
		if embedded != nil {
			inspectSkillFiles(ctx, embedded, embedded.Open, in.File, &out)
		} else if dir != "" {
			inspectDiskSkill(ctx, dir, in.File, &out)
		}
	case assistantwire.SkillInspectCLI:
		if !shellcmd.NameRe.MatchString(in.Launcher) {
			out.Status = assistantwire.SkillInspectUnavailable
			return out
		}
		catalog, err := n.skillCatalog(ctx, skillCatalogRequest{Owner: in.Owner, Machine: in.Machine.String(), Cwd: in.Cwd,
			Launcher: in.Launcher, ConfigDir: in.ConfigDir, readOnly: true})
		if err != nil {
			out.Status = assistantwire.SkillInspectUnavailable
			return out
		}
		var dir string
		for _, skill := range catalog.Skills {
			if skill.Name == in.Name {
				if dir != "" {
					out.Status = assistantwire.SkillInspectUnavailable // the name identifies more than one skill
					return out
				}
				dir = skill.Directory
			}
		}
		if dir != "" {
			out.Source = assistantwire.SkillInspectLocalCLI
			inspectDiskSkill(ctx, dir, in.File, &out)
		}
	}
	return out
}

func inspectDiskSkill(ctx context.Context, dir, file string, out *assistantwire.SkillInspection) {
	localext.InspectDiskSkill(ctx, dir, file, out, openNoBlockInRoot)
}

func inspectSkillFiles(ctx context.Context, files fs.FS, open func(string) (fs.File, error), file string, out *assistantwire.SkillInspection) {
	localext.InspectSkillFiles(ctx, files, open, file, out)
}

func readSkillText(open func(string) (fs.File, error), path string) ([]byte, int64, bool) {
	return localext.ReadSkillText(open, path)
}
