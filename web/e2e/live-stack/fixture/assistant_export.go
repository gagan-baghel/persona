package assistant

// Browser-only live-stack fixture: seed the manager's real books with the conversations, directions and open plan
// the demo drives. The routes, plan start, plan-to-pipeline creation, catalog and pipeline transitions that follow are
// the production implementations; only the model's act of proposing the plan is replaced by this seed.

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// FixtureSeedWorkspace makes main the Persona conversation and resolves each named direction from the manager's real
// directions book, without a database (the fixture's manager is storeless).
func FixtureSeedWorkspace(ctx context.Context, s *Service, main, machine string, directions map[string]string) error {
	if _, err := s.updateSettings(ctx, func(v *Settings) error {
		v.Main, v.MachineID, v.MainMachineID = main, machine, machine
		v.Leaders = v.Leaders[:0]
		for id := range directions {
			v.Leaders = append(v.Leaders, id)
		}
		return nil
	}); err != nil {
		return err
	}
	now := time.Now().UTC()
	b := &s.directions
	b.mu.Lock()
	defer b.mu.Unlock()
	if !s.directionsLocked(ctx) {
		return errDirectionUnavailable
	}
	for id, name := range directions {
		b.m[id] = &direction{MachineID: machine, By: directionByUser, At: now, Name: name, NameBy: directionByUser}
	}
	return nil
}

// FixtureRenameDirection changes only the direction's display name, leaving settings and the manager's session
// publication alone (the bilingual demo switches names between browser variants).
func FixtureRenameDirection(ctx context.Context, s *Service, id, name string) error {
	b := &s.directions
	b.mu.Lock()
	defer b.mu.Unlock()
	if !s.directionsLocked(ctx) {
		return errDirectionUnavailable
	}
	if d := b.m[id]; d != nil {
		d.Name, d.NameBy = name, directionByUser
	}
	return nil
}

// FixtureTaskPlan runs the real task_plan tool path for the fixture: the plan's authorization, automatic start,
// to-do creation and plan-to-pipeline hand-off are the production implementations.
func FixtureTaskPlan(ctx context.Context, s *Service, machine, session string, args json.RawMessage) (string, error) {
	return s.taskPlanFrom(ctx, machine, session, args, nil)
}

// FixtureSeedPlan puts an open plan in a conversation's real feed, as the assistant's task_plan tool would, with an
// optional role pipeline the plan card shows before the owner starts it.
func FixtureSeedPlan(ctx context.Context, s *Service, planID, conversation, title, prompt, machine, cwd string, pipeline *assistantwire.RolePipelinePlanSpec) error {
	now := time.Now().UTC()
	p := &TaskPlan{
		ID: planID, Conversation: conversation, State: planOpen, CreatedAt: now, UpdatedAt: now,
		Tasks: []PlanTask{{Title: title, Prompt: prompt, Machine: machine, Cwd: cwd, RolePipeline: pipeline}},
	}
	if err := s.savePlan(ctx, p); err != nil {
		return err
	}
	if _, err := s.appendFeed(ctx, conversation, feedPlan, p.ID, map[string]any{"plan": p}); err != nil {
		return err
	}
	s.publishTaskPlan(ctx, p)
	return nil
}
