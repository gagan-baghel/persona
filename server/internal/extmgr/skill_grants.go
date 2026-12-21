package extmgr

import (
	"context"
	"fmt"
	"sync"

	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/extension"
)

// Granted skills (#16265, docs/assistant/office.md "From the office extension"): the host's own table
// (assistantskills.SkillGrant) names the one extension whose skill may take a built-in skill's place, and the programs
// of it that run without asking. The manager grants it only to that extension's package from the official market
// (officialPackage: installed from the official market, verified with the official signing key or a retired one; never
// `extension dev`, a local upload or a private market's package), and the node takes the grant only for what its own
// table names. Every other skill of that name (another extension's, a data skill, a package skill without the named
// programs) is left out, so the name stays the built-in's.

// skillGranted says, for skill s of p named name on the computers, whether the name is one the host grants (reserved)
// and whether this skill is granted it. specOf is the markets' spec by id (marketSpec), asked only for a reserved name.
func skillGranted(p *extension.Extension, s extension.SkillItem, name string, specOf func(id string) (string, bool)) (reserved, granted bool) {
	reserved, matches := matchesSkillGrant(p, s, name)
	return reserved, matches && officialPackage(p.Record, specOf)
}

// matchesSkillGrant checks the package and program names independently of the installation's provenance.
func matchesSkillGrant(p *extension.Extension, s extension.SkillItem, name string) (reserved, matches bool) {
	skill, ext, programs, ok := assistantskills.SkillGrant(name)
	if !ok {
		return false, false
	}
	if name != skill || p.Record.ID != ext || s.Dir == "" || s.FromData() {
		return true, false
	}
	for _, prog := range programs {
		if _, ok := s.Programs[prog]; !ok {
			return true, false
		}
	}
	return true, true
}

// assistantGrant is skillGranted for the assistant's skills (plugins.assistant, every message). The markets can be
// unreadable only before the manager first reads them (after that they are kept in memory); an official package would
// then count as any other, and the assistant's computer would drop its granted skill and put the built-in back until
// the next answer. So while they cannot be read, the package's own record decides alone: installed from a market,
// verified with the official signing key or a retired one (everything officialPackage asks but the market's address
// now). The markets are read once per answer (readable), and only when a reserved name is asked about.
func (ps *extensions) assistantGrant(p *extension.Extension, s extension.SkillItem, name string, readable func() bool) (reserved, granted bool) {
	if _, _, _, ok := assistantskills.SkillGrant(name); !ok {
		return false, false
	}
	if !readable() {
		return skillGranted(p, s, name, func(string) (string, bool) { return extension.Official.Spec, true })
	}
	return skillGranted(p, s, name, ps.h.marketSpec)
}

// marketsReadable is, once per call of it, whether the manager can read its markets (marketsLoad); true without a
// market store (no market can name a package then, and none is official).
func (ps *extensions) marketsReadable() func() bool {
	var once sync.Once
	var ok bool
	return func() bool {
		once.Do(func() {
			h := ps.h
			if h == nil || h.marketsState() == nil || h.marketStore() == nil {
				ok = h != nil
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), moduleMarketWait)
			defer cancel()
			if err := h.marketsLoad(ctx); err != nil {
				ps.dataLog("grants/markets", fmt.Sprintf("granted skills: the markets cannot be read, the packages' records decide (%v)", err))
				return
			}
			ps.dataLogged.Delete("grants/markets")
			ok = true
		})
		return ok
	}
}

// reservedSkillLog logs once, while it lasts, that a skill of a reserved name was left out; reservedSkillSent ends that.
func (ps *extensions) reservedSkillLog(extensionID, name, where string) {
	ps.dataLog("grants/"+extensionID+"/"+name+"/"+where, fmt.Sprintf("plugin %s: skill %s: not sent to %s, the name is Persona's built-in skill's and only the official package granted it may take it", extensionID, name, where))
}

// reservedSkillSent forgets the line reservedSkillLog logged, the skill granted again: losing it again is logged.
func (ps *extensions) reservedSkillSent(extensionID, name, where string) {
	ps.dataLogged.Delete("grants/" + extensionID + "/" + name + "/" + where)
}
