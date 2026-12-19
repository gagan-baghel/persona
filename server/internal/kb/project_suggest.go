package kb

import (
	"cmp"
	"slices"
	"strings"
)

// Suggest ranks the live projects (neither ignored nor merged) that texts name, best first, at most limit of them
// (#31854). A word that is a project term counts three, one that contains a term one. A text names a project when, normalized as names are (normName), it is or contains the project's name,
// slug or one of its aliases; generic aliases (tooGenericAlias) never match. Ties go to the more recently updated
// project, then the smaller slug, so the answer does not depend on directory order.
func (l *ProjectLookup) Suggest(texts []string, limit int) []*Project {
	if limit <= 0 {
		return nil
	}
	var words []string
	for _, t := range texts {
		if n := normName(t); n != "" {
			words = append(words, n)
		}
	}
	if len(words) == 0 {
		return nil
	}
	type scored struct {
		p     *Project
		score int
	}
	var ranked []scored
	for _, lp := range l.projects {
		p := lp.p
		if !p.Live() || p.Status == "ignored" {
			continue
		}
		terms := append([]string{lp.name, strings.ReplaceAll(p.Slug, "-", "")}, lp.aliases...)
		score := 0
		for _, w := range words {
			score += termScore(w, terms)
		}
		if score > 0 {
			ranked = append(ranked, scored{p, score})
		}
	}
	slices.SortFunc(ranked, func(a, b scored) int {
		return cmp.Or(
			cmp.Compare(b.score, a.score),
			b.p.Updated.Compare(a.p.Updated),
			cmp.Compare(a.p.Slug, b.p.Slug),
		)
	})
	var out []*Project
	for _, r := range ranked[:min(len(ranked), limit)] {
		out = append(out, r.p)
	}
	return out
}

// termScore is how strongly the normalized word w names one of terms: 3 when it is one, 1 when it contains one, else 0.
func termScore(w string, terms []string) int {
	best := 0
	for _, t := range terms {
		if t == "" || tooGenericAlias(t) {
			continue
		}
		switch {
		case w == t:
			return 3
		case strings.Contains(w, t):
			best = 1
		}
	}
	return best
}
