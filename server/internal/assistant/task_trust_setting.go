package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/settings"
)

// tasks.trust in persona_settings (#8095): the kinds of tasks that start without a plan card, each one computer, one
// directory with its subdirectories (task_trust_scope.go) and read or edit. get lists them; add and remove change one
// once the user approves on the phone, as every other setting. The plan card's "Start these directly" and a rule
// suggestion's Always still remember the kind of the plan in front of the user.

func (s *Service) trustSetting() ownSetting {
	return ownSetting{Setting: Setting{Key: trustSetting, Title: "Tasks that start without asking", Actions: []string{"get", "add", "remove"},
		About: "the kinds of task_plan tasks that start at once instead of waiting for Start on a plan card: one computer, one " +
			"directory and every directory under it, reading or changing files. The plan card's \"Start these directly\" adds the kind " +
			"in front of the user; add one here only when the user asked for it (name the computer and the folder they named). " +
			"add refuses \"/\", a directory right under it and the computer's home (an older entry for one covers only that exact directory)",
		Value: `add / remove: {"machine": "<computer id or name>", "directory": "<absolute path or ~/…>", "access": "edit" (the default) or "read"}`},
		get: s.getTrustSetting, change: s.changeTrustSetting}
}

// getTrustSetting lists the remembered kinds as the assistant reads them.
func (s *Service) getTrustSetting(ctx context.Context) (string, error) {
	have, err := s.trustedKindsErr(ctx)
	if err != nil {
		return "", err
	}
	homes := s.trustHomes(ctx)
	return settings.FormatTrustList(have, func(machine, dir string) bool {
		d := trustDir(dir, homes[machine])
		return d != "" && trustTreeDir(d, homes[machine])
	}), nil
}

func (s *Service) trustDeviceLookup(ctx context.Context) func(string) settings.TrustDevice {
	return func(query string) settings.TrustDevice {
		m, known := s.machineByName(ctx, query)
		return settings.NewTrustDevice(known, m.ID, m.Name, settings.NewTrustHome(m.Home, m.HomeReal))
	}
}

// changeTrustSetting is add or remove of one kind, waiting for the phone.
func (s *Service) changeTrustSetting(ctx context.Context, action string, raw json.RawMessage) (*ownChange, error) {
	if _, _, _, err := settings.ParseTrustSettingValue(raw); err != nil {
		return nil, err
	}
	if s.store() == nil {
		return nil, errors.New("no database on this hub")
	}
	have, err := s.trustedKindsErr(ctx)
	if err != nil {
		return nil, err
	}
	working := maps.Clone(have)
	if working == nil {
		working = map[string]bool{}
	}
	homes := toSettingsTrustHomes(s.trustHomes(ctx))
	step, err := settings.EvaluateTrustChange(nil, working, homes, action, raw, s.trustDeviceLookup(ctx), func() string { return s.machineIDs(ctx) })
	if err != nil {
		return nil, err
	}
	if !step.Changed() {
		return &ownChange{summary: step.NoopSummary()}, nil
	}
	return &ownChange{
		cardText:       step.CardText,
		proposalDigest: step.Digest(),
		apply: func(ctx context.Context) (string, error) {
			if err := s.editTrust(ctx, func(cur map[string]bool) {
				if step.Action() == "add" {
					cur[step.AddedKey()] = true
					return
				}
				for _, k := range step.RemovedKeys() {
					delete(cur, k)
				}
			}); err != nil {
				return "", err
			}
			return step.AppliedText(), nil
		},
	}, nil
}

// applyTrustBatch commits a validated batch tasks.trust transition atomically under trustMu.
func (s *Service) applyTrustBatch(ctx context.Context, initial, working map[string]bool) error {
	return s.editTrustErr(ctx, func(have map[string]bool) error {
		if !maps.Equal(have, initial) {
			return approvalops.ErrStale
		}
		clear(have)
		maps.Copy(have, working)
		return nil
	})
}

// editTrust changes tasks.trust under trustMu, reading it again first; a failed read changes nothing.
func (s *Service) editTrust(ctx context.Context, edit func(have map[string]bool)) error {
	return s.editTrustErr(ctx, func(have map[string]bool) error { edit(have); return nil })
}

func (s *Service) editTrustErr(ctx context.Context, edit func(have map[string]bool) error) error {
	st := s.store()
	if st == nil {
		return errors.New("no store")
	}
	s.tasks.trustMu.Lock()
	defer s.tasks.trustMu.Unlock()
	have, err := s.trustedKindsErr(ctx)
	if err != nil {
		return err
	}
	if err := edit(have); err != nil {
		return err
	}
	keys := make([]string, 0, len(have))
	for k := range have {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return st.PutSetting(ctx, trustSetting, keys)
}
