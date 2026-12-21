package spaceprofileadapt

import (
	"errors"
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/spaceprofile"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// FromConfig builds a track's effective profile from its registry config. The root's trackEntry is deliberately not
// part of this package: passing the primitive fields keeps the glue in the component rather than the assistant root.
func FromConfig(slug, dirName string, c assistantwire.TrackKindConfig, seat string) Record {
	r, err := Context(Record{Slug: slug, DirName: dirName, WorkDirRoot: c.WorkDirRoot, Domain: c.Domain,
		Projects: c.Projects, ContextMode: c.Context, SupervisionPolicy: c.Supervision, Assembly: c.Assembly}, seat)
	if err != nil {
		return Record{Slug: slug, DirName: dirName, WorkDirRoot: c.WorkDirRoot, Domain: "", ContextMode: "none", Assembly: "track"}
	}
	return r
}

// Context resolves a track's effective policy after kind and per-space overrides.
// Named spaces default to work isolation. Main preserves the unscoped reader.
func Context(r Record, seat string) (Record, error) {
	if r.Domain == "" {
		switch r.Slug {
		case "":
		case "life", "health":
			r.Domain = r.Slug
		default:
			r.Domain = "work"
		}
	}
	policy, err := parseContext(r, seat)
	if err != nil {
		return Record{}, err
	}
	out := contextProjection{record: r}
	out.record.Projects = nil
	out.record.SupervisorID = seat
	policy.Accept(&out)
	return out.record, nil
}

type contextProjection struct{ record Record }

func (p *contextProjection) VisitContext(d spaceprofile.Domain, m spaceprofile.ContextMode, s spaceprofile.SupervisionPolicy) {
	p.record.Domain, p.record.ContextMode, p.record.SupervisionPolicy = d.Wire(), m.Wire(), s.Wire()
}
func (p *contextProjection) VisitProject(project spaceprofile.Project) {
	p.record.Projects = append(p.record.Projects, project.Wire())
}

func parseContext(r Record, seat string) (spaceprofile.Context, error) {
	var empty spaceprofile.Context
	domain, df := outcome.Unpack(spaceprofile.ParseDomain(r.Domain))
	mode, mf := outcome.Unpack(spaceprofile.ParseContextMode(r.ContextMode))
	policy, pf := outcome.Unpack(spaceprofile.ParseSupervisionPolicy(r.SupervisionPolicy))
	supervisor, sf := outcome.Unpack(spaceprofile.ParseSupervisorID(seat))
	if df != nil || mf != nil || pf != nil || sf != nil {
		return empty, errors.New("invalid space context configuration")
	}
	var projects []spaceprofile.Project
	for _, raw := range r.Projects {
		project, f := outcome.Unpack(spaceprofile.ParseProject(raw))
		if f != nil {
			return empty, errors.New("projects: expected project slugs")
		}
		if !slices.Contains(projects, project) {
			projects = append(projects, project)
		}
	}
	return spaceprofile.NewContext(domain, projects, mode, spaceprofile.ResolveSupervision(policy, supervisor)), nil
}
