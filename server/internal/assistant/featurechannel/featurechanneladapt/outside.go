package featurechanneladapt

import "github.com/nwverse/persona/server/internal/assistant/featurechannel"

// outside is what the manager's own config, the environment and the settings kept outside Record say for the features
// they still decide (spec/features.yaml `lock`, `file_default`, and a stored choice in a setting of its own). The zero
// outside says nothing; of two values of one kind for a feature, the later wins.
type outside struct {
	locks, defaults, choices []outsideSaid
}

// outsideSaid is one value outside holds.
type outsideSaid struct {
	feature featurechannel.Feature
	on      bool
}

// WithLock is r with feature f locked on or off by manager.json or the environment: it wins over every choice.
func (r Record) WithLock(f featurechannel.Feature, on bool) Record {
	r.outside.locks = append(append([]outsideSaid(nil), r.outside.locks...), outsideSaid{f, on})
	return r
}

// WithFileDefault is r with manager.json's default for feature f, used while nobody has chosen.
func (r Record) WithFileDefault(f featurechannel.Feature, on bool) Record {
	r.outside.defaults = append(append([]outsideSaid(nil), r.outside.defaults...), outsideSaid{f, on})
	return r
}

// WithChoiceElsewhere is r with the owner's choice for feature f, kept in a setting of its own rather than in r.
func (r Record) WithChoiceElsewhere(f featurechannel.Feature, on bool) Record {
	r.outside.choices = append(append([]outsideSaid(nil), r.outside.choices...), outsideSaid{f, on})
	return r
}

// choose is choices with what o says.
func (o outside) choose(choices featurechannel.Choices) featurechannel.Choices {
	for _, said := range o.locks {
		choices = choices.WithLock(said.feature, toggle(said.on))
	}
	for _, said := range o.defaults {
		choices = choices.WithFileDefault(said.feature, toggle(said.on))
	}
	for _, said := range o.choices {
		choices = choices.WithOverride(said.feature, toggle(said.on))
	}
	return choices
}

// decides says whether o holds a lock, a default or the owner's choice for feature f.
func (o outside) decides(f featurechannel.Feature) bool {
	for _, said := range append(append(append([]outsideSaid(nil), o.locks...), o.defaults...), o.choices...) {
		if said.feature == f {
			return true
		}
	}
	return false
}
