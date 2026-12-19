package spaceprofile

import (
	"strings"

	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Domain is the declared memory boundary. The zero Domain is unspecified.
type Domain struct{ domain string }

// ParseDomain accepts only supported declarations and the legacy absence.
func ParseDomain(raw string) (out outcome.Of[Domain, Fail]) {
	switch raw {
	case "", "work", "life", "health", "general":
		return out.Ok(Domain{domain: raw})
	}
	return out.Err(invalidParts(wrong(nil, false, "spaceprofile.domain.invalid", "domain")))
}

// Wire returns the configured domain for adapters.
func (d Domain) Wire() string { return d.domain }

// ContextMode selects how much space context is carried. The zero ContextMode is unspecified.
type ContextMode struct{ contextMode string }

// ParseContextMode checks the context setting.
func ParseContextMode(raw string) (out outcome.Of[ContextMode, Fail]) {
	switch raw {
	case "", "track":
		return out.Ok(ContextMode{contextMode: "track"})
	case "engineering", "none":
		return out.Ok(ContextMode{contextMode: raw})
	}
	return out.Err(invalidParts(wrong(nil, false, "spaceprofile.context.invalid", "context")))
}

// Wire names the effective context mode for adapters.
func (m ContextMode) Wire() string {
	return m.contextMode
}

// SupervisionPolicy is the routing preference. The zero SupervisionPolicy is unspecified.
type SupervisionPolicy struct{ supervisionPolicy string }

// ParseSupervisionPolicy validates the background supervision setting.
func ParseSupervisionPolicy(raw string) (out outcome.Of[SupervisionPolicy, Fail]) {
	switch raw {
	case "", "none":
		return out.Ok(SupervisionPolicy{supervisionPolicy: "none"})
	case "leaders", "routine":
		return out.Ok(SupervisionPolicy{supervisionPolicy: raw})
	}
	return out.Err(invalidParts(wrong(nil, false, "spaceprofile.supervision.invalid", "supervision")))
}

// ResolveSupervision gives an appointed space lead precedence over background defaults.
func ResolveSupervision(p SupervisionPolicy, seat SupervisorID) SupervisionPolicy {
	if !seat.IsNone() {
		return SupervisionPolicy{supervisionPolicy: "space_lead"}
	}
	return p
}

// Wire names the effective supervision policy for adapters.
func (p SupervisionPolicy) Wire() string {
	return p.supervisionPolicy
}

// Project is a knowledge base slug. The zero Project is absent.
type Project struct{ project string }

// ParseProject checks a single project binding.
func ParseProject(raw string) (out outcome.Of[Project, Fail]) {
	if len(raw) > 128 || strings.TrimSpace(raw) == "" || !ParseSlug(raw).IsOk() {
		return out.Err(invalidParts(wrong(nil, false, "spaceprofile.project.invalid", "project")))
	}
	return out.Ok(Project{project: raw})
}

// Wire names a project for adapters.
func (p Project) Wire() string { return p.project }

// Context is the policy attached to a space. The zero Context is unconfigured.
// Bindings retain their order, with the default project first.
type Context struct {
	domain      Domain
	projects    []Project
	mode        ContextMode
	supervision SupervisionPolicy
}

// NewContext owns a copy of the bindings so a configuration edit cannot
// change a profile that a conversation is already reading.
func NewContext(domain Domain, projects []Project, mode ContextMode, policy SupervisionPolicy) Context {
	return Context{domain: domain, projects: append([]Project(nil), projects...), mode: mode, supervision: policy}
}

// ContextVisitor receives the resolved policy and ordered project bindings.
type ContextVisitor interface {
	VisitContext(Domain, ContextMode, SupervisionPolicy)
	VisitProject(Project)
}

// Accept presents the effective configuration to an adapter.
func (c Context) Accept(v ContextVisitor) {
	v.VisitContext(c.domain, c.mode, c.supervision)
	for _, project := range c.projects {
		v.VisitProject(project)
	}
}
