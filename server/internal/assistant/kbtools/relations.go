package kbtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kb/kbrel"
	"github.com/nwverse/persona/server/internal/kbwire"
)

type relationAddArg struct {
	Kind   string `json:"kind"`
	To     string `json:"to"`
	Weight int    `json:"weight,omitempty"`
	Basis  string `json:"basis,omitempty"`
	Source string `json:"source,omitempty"`
}

type relationRemoveArg struct {
	Kind string `json:"kind"`
	To   string `json:"to"`
}

func rawObjectFields(raw json.RawMessage) map[string]json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil
	}
	return fields
}

func hasRelationFields(raw json.RawMessage) bool {
	fields := rawObjectFields(raw)
	_, add := fields["relations_add"]
	_, remove := fields["relations_remove"]
	return add || remove
}

func relationOnlyUpdate(raw json.RawMessage) bool {
	fields := rawObjectFields(raw)
	if len(fields) == 0 || !hasRelationFields(raw) {
		return false
	}
	for name := range fields {
		switch name {
		case "kind", "id", "relations_add", "relations_remove":
		default:
			return false
		}
	}
	return true
}

func relationGetPeople(ctx context.Context, engine *kb.Engine, kind, id string, outward bool, allow func(string) bool) (key, self []string) {
	if outward || kind != kb.KindProject || engine == nil || engine.Store == nil {
		return nil, nil
	}
	resolved, _ := engine.ResolveEntityID(kind, id, allow)
	project, ok := engine.Store.Project(resolved)
	if !ok || project == nil || !project.Live() {
		return nil, nil
	}
	caller := kbrel.CallerFromContext(ctx)
	target := kb.KindProject + "/" + resolved
	key = kbrel.KeyPeople(engine.Store.Relations(), target, caller, 12)
	if len(key) == 0 {
		// Preserve the old ordering byte-for-byte when no visible key edge exists.
		return nil, nil
	}
	for _, personID := range project.People {
		if person, ok := engine.Store.Person(personID); ok && person != nil && person.Status == "self" {
			self = append(self, personID)
		}
	}
	return key, self
}

func (c *Component) relationTool(ctx context.Context, engine *kb.Engine, args json.RawMessage) (string, error) {
	caller := kbrel.CallerFromContext(ctx)
	if !kbrel.CanWrite(caller) {
		return "", errors.New("relations require a known writable assistant space; nothing was saved")
	}
	var a struct {
		Kind            string              `json:"kind"`
		ID              string              `json:"id"`
		RelationsAdd    []relationAddArg    `json:"relations_add,omitempty"`
		RelationsRemove []relationRemoveArg `json:"relations_remove,omitempty"`
	}
	if err := knowledge.DecodeParams("kb_relations", args, &a); err != nil {
		return "", err
	}
	if err := c.host.CheckWrite(ctx, args); err != nil {
		return "", err
	}
	if inspect := WriteInspectOf(ctx); inspect != nil {
		if text := UpdateWriteText(args); text != "" {
			cats, err := inspect(text)
			if err != nil {
				return "", err
			}
			if len(cats) > 0 {
				return "", fmt.Errorf("this isn't written to knowledge-base relations: relation metadata carries sensitive categories (scene: kb_write, rule: deny, categories: %s); record sensitive notes on the entity with kb_update instead. Nothing was saved", strings.Join(cats, ", "))
			}
		}
	}
	if err := validateRelationPayload(engine, caller, a.Kind, a.ID, a.RelationsAdd, a.RelationsRemove); err != nil {
		return "", err
	}
	if err := applyRelationArgs(ctx, engine, a.Kind, a.ID, a.RelationsAdd, a.RelationsRemove); err != nil {
		return "", err
	}
	return "Saved relations for " + a.Kind + "/" + a.ID + ".", nil
}

func validateRelationPayload(engine *kb.Engine, caller *kbrel.Caller, fromKind, fromID string, adds []relationAddArg, removes []relationRemoveArg) error {
	if fromKind != kb.KindProject && fromKind != kb.KindPerson && fromKind != kb.KindTopic {
		return errors.New("relations are supported only for projects, people and topics")
	}
	from := fromKind + "/" + fromID
	if resolved, _ := engine.ResolveEntityID(fromKind, fromID, nil); relationEntityExists(engine, fromKind, resolved) {
		from = kbrel.Ref(fromKind, resolved)
	}
	for _, arg := range adds {
		to, err := resolveRelationTarget(engine, fromKind, arg.Kind, arg.To, true)
		if err != nil {
			return err
		}
		edge := kbwire.Relation{From: from, Kind: arg.Kind, To: to, Weight: arg.Weight, Basis: arg.Basis, Source: arg.Source,
			Origin: kbwire.RelationOriginAgent, Space: caller.Space}
		if _, err := kbrel.Normalize(edge); err != nil {
			return err
		}
	}
	for _, arg := range removes {
		to, err := resolveRelationTarget(engine, fromKind, arg.Kind, arg.To, false)
		if err != nil {
			return err
		}
		edge := kbwire.Relation{From: from, Kind: arg.Kind, To: to, Origin: kbwire.RelationOriginAgent, Space: caller.Space}
		if _, err := kbrel.Normalize(edge); err != nil {
			return err
		}
	}
	return nil
}

func applyRelationArgs(ctx context.Context, engine *kb.Engine, kind, id string, adds []relationAddArg, removes []relationRemoveArg) error {
	caller := kbrel.CallerFromContext(ctx)
	if !kbrel.CanWrite(caller) {
		return errors.New("relations require a known writable assistant space")
	}
	if kind != kb.KindProject && kind != kb.KindPerson && kind != kb.KindTopic {
		return errors.New("relations are supported only for projects, people and topics")
	}
	resolved, _ := engine.ResolveEntityID(kind, id, nil)
	if !relationEntityExists(engine, kind, resolved) {
		return fmt.Errorf("%s/%s: %w", kind, id, kb.ErrNotFound)
	}
	from := kbrel.Ref(kind, resolved)
	normalizedAdds := make([]kbwire.Relation, 0, len(adds))
	for _, arg := range adds {
		to, err := resolveRelationTarget(engine, kind, arg.Kind, arg.To, true)
		if err != nil {
			return err
		}
		normalizedAdds = append(normalizedAdds, kbwire.Relation{
			From: from, Kind: arg.Kind, To: to, Weight: arg.Weight, Basis: arg.Basis, Source: arg.Source,
			Origin: kbwire.RelationOriginAgent, Space: caller.Space,
		})
	}
	normalizedRemoves := make([]kbwire.Relation, 0, len(removes))
	for _, arg := range removes {
		to, err := resolveRelationTarget(engine, kind, arg.Kind, arg.To, false)
		if err != nil {
			return err
		}
		normalizedRemoves = append(normalizedRemoves, kbwire.Relation{
			From: from, Kind: arg.Kind, To: to, Origin: kbwire.RelationOriginAgent, Space: caller.Space,
		})
	}
	return engine.Store.UpdateRelations(normalizedAdds, normalizedRemoves)
}

func relationTargetKinds(fromKind, relationKind string) ([]string, error) {
	switch relationKind {
	case kbwire.RelationOwns, kbwire.RelationDecidesFor:
		if fromKind == kb.KindPerson {
			return []string{kb.KindProject, kb.KindTopic}, nil
		}
	case kbwire.RelationReportsTo:
		if fromKind == kb.KindPerson {
			return []string{kb.KindPerson}, nil
		}
	case kbwire.RelationDependsOn:
		if fromKind == kb.KindProject {
			return []string{kb.KindProject, kb.KindTopic}, nil
		}
	case kbwire.RelationConsumesFrom:
		if fromKind == kb.KindProject {
			return []string{kb.KindProject}, nil
		}
	case kbwire.RelationOverlapsWith:
		if fromKind == kb.KindProject || fromKind == kb.KindTopic {
			return []string{fromKind}, nil
		}
	}
	return nil, fmt.Errorf("relation %s is not valid from %s", relationKind, fromKind)
}

func resolveRelationTarget(engine *kb.Engine, fromKind, relationKind, to string, mustExist bool) (string, error) {
	to = strings.TrimSpace(to)
	candidates, err := relationTargetKinds(fromKind, relationKind)
	if err != nil {
		return "", err
	}
	if targetKind, targetID, ok := kbrel.SplitRef(to); ok {
		allowed := false
		for _, candidate := range candidates {
			allowed = allowed || targetKind == candidate
		}
		if !allowed {
			return "", fmt.Errorf("relation %s cannot point to %s", relationKind, to)
		}
		if mustExist {
			resolved, _ := engine.ResolveEntityID(targetKind, targetID, nil)
			if !relationEntityExists(engine, targetKind, resolved) {
				return "", fmt.Errorf("relation target %s: %w", to, kb.ErrNotFound)
			}
			targetID = resolved
		}
		return kbrel.Ref(targetKind, targetID), nil
	}
	if to == "" || strings.Contains(to, "/") {
		return "", fmt.Errorf("invalid relation target %q", to)
	}
	for _, targetKind := range candidates {
		resolved, _ := engine.ResolveEntityID(targetKind, to, nil)
		if relationEntityExists(engine, targetKind, resolved) {
			return kbrel.Ref(targetKind, resolved), nil
		}
	}
	if mustExist {
		return "", fmt.Errorf("relation target %s: %w", to, kb.ErrNotFound)
	}
	// A removal may name an entity that has already disappeared. With an ambiguous target kind the caller should use
	// the full kind/id reference; prefer projects for the common bare project slug.
	return kbrel.Ref(candidates[0], to), nil
}

func relationEntityExists(engine *kb.Engine, kind, id string) bool {
	if engine == nil || engine.Store == nil || id == "" {
		return false
	}
	switch kind {
	case kb.KindProject:
		p, ok := engine.Store.Project(id)
		return ok && p != nil && p.Live()
	case kb.KindPerson:
		p, ok := engine.Store.Person(id)
		return ok && p != nil
	case kb.KindTopic:
		topic, ok := engine.Store.Topic(id)
		return ok && topic != nil
	}
	return false
}
