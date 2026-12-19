// Package isolatedreview provides shared zero-tool isolated review selection,
// dynamic output token sizing, trusted-machine checks, and direct API dispatch.
//
//persona:layer application
package isolatedreview

import (
	"cmp"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

type entry[Run any] struct {
	option  extwire.WebBundleReviewOption
	machine wireids.MachineID
	run     Run
	open    func(extwire.WebBundleReviewerSelection) (wireids.MachineID, Run, error)
}

// Catalog holds the isolated reviewers available for a request, prioritizing
// the preferred binding first, then direct APIs, then local launchers.
type Catalog[Run any] struct {
	preferred   assistantwire.ModelBinding
	reviewers   []entry[Run]
	unavailable func() error
	invalid     func() error
}

// NewCatalog returns an isolated reviewer catalog preferring preferred when offered.
func NewCatalog[Run any](preferred assistantwire.ModelBinding, unavailable, invalid func() error) Catalog[Run] {
	return Catalog[Run]{
		preferred:   preferred,
		unavailable: unavailable,
		invalid:     invalid,
	}
}

// Offer registers a candidate reviewer when its open callback succeeds.
func (c *Catalog[Run]) Offer(option extwire.WebBundleReviewOption, open func(extwire.WebBundleReviewerSelection) (wireids.MachineID, Run, error)) {
	if c.preferred.Provider == option.Provider && c.preferred.Orchestrator.Empty() {
		binding := extwire.WebBundleReviewerSelection{
			Provider: option.Provider,
			Model:    cmp.Or(c.preferred.Model, option.Model),
			Effort:   cmp.Or(c.preferred.Effort, option.Effort),
		}
		if machine, run, err := open(binding); err == nil {
			option.WebBundleReviewerSelection, option.Default = binding, true
			c.reviewers = append(c.reviewers, entry[Run]{option: option, machine: machine, run: run, open: open})
			return
		}
	}
	if machine, run, err := open(option.WebBundleReviewerSelection); err == nil {
		c.reviewers = append(c.reviewers, entry[Run]{option: option, machine: machine, run: run, open: open})
	}
}

func (c Catalog[Run]) defaultIndex() int {
	if i := slices.IndexFunc(c.reviewers, func(r entry[Run]) bool { return r.option.Default }); i >= 0 {
		return i
	}
	if i := slices.IndexFunc(c.reviewers, func(r entry[Run]) bool { return r.option.Direct }); i >= 0 {
		return i
	}
	return 0
}

// Options returns normalized reviewer choices with a single effective default marked.
func (c Catalog[Run]) Options() []extwire.WebBundleReviewOption {
	options := make([]extwire.WebBundleReviewOption, 0, len(c.reviewers))
	preferred := c.defaultIndex()
	for i, r := range c.reviewers {
		option := r.option
		option.Default = i == preferred
		modelID := extwire.WebBundleReviewModelID(option.Model)
		option.Models = slices.Clone(option.Models)
		for j := range option.Models {
			option.Models[j].Default = option.Models[j].ID == modelID
		}
		if len(option.Models) == 0 && proto.ValidModelID(option.Model) {
			option.Models = []extwire.WebBundleReviewModel{{ID: modelID, DefaultEffort: option.Effort, Default: true}}
		}
		options = append(options, option)
	}
	return options
}

// Select returns the automatic default reviewer (when request is nil) or resolves an explicit pick.
func (c Catalog[Run]) Select(request *extwire.WebBundleReviewerSelection) (wireids.MachineID, Run, error) {
	var zero Run
	if request == nil {
		if len(c.reviewers) == 0 {
			return "", zero, c.errUnavailable()
		}
		r := c.reviewers[c.defaultIndex()]
		return r.machine, r.run, nil
	}
	for _, r := range c.reviewers {
		if r.option.Provider != request.Provider {
			continue
		}
		selection := r.option.WebBundleReviewerSelection
		if request.Model != "" && request.Model != selection.Model {
			selection.Model, selection.Effort = request.Model, ""
		}
		selection.Effort = cmp.Or(request.Effort, selection.Effort)
		if selection == r.option.WebBundleReviewerSelection {
			return r.machine, r.run, nil
		}
		return r.open(selection)
	}
	return "", zero, c.errInvalid()
}

func (c Catalog[Run]) errUnavailable() error {
	if c.unavailable != nil {
		return c.unavailable()
	}
	return ErrUnavailable
}

func (c Catalog[Run]) errInvalid() error {
	if c.invalid != nil {
		return c.invalid()
	}
	return ErrInvalidReviewer
}
