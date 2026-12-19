package wire

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// SurfaceStreamProtocol is the protocol version of UI v14 assistant surface patch streaming.
const SurfaceStreamProtocol = 2

// SurfaceState represents the lifecycle state of a stream protocol 2 surface.
type SurfaceState string

const (
	SurfaceStateIdle      SurfaceState = "idle"
	SurfaceStateStreaming SurfaceState = "streaming"
	SurfaceStateCommitted SurfaceState = "committed"
	SurfaceStateAborted   SurfaceState = "aborted"
)

// surfaceModelState holds the validated reactive DataModel entries while streaming.
type surfaceModelState map[string]any

// SurfaceReducer maintains the server-side or client-side authoritative state of one stream protocol 2 surface.
// Persistent actions (reply, open) stay strictly read-only locked until surface_commit passes CheckAssistantView
// and durable registration succeeds.
type SurfaceReducer struct {
	SurfaceID   SurfaceID
	State       SurfaceState
	LastSeq     int64
	Registered  bool
	ViewKey     string
	Version     int64
	AbortReason string

	title       string
	fallback    string
	displayMode string
	model       surfaceModelState
	sections    []surfaceSection
	committed   *View
}

type surfaceSection struct {
	key    string
	title  string
	footer string
	items  []Component
}

// NewSurfaceReducer constructs a fresh stream protocol 2 surface reducer in idle state.
func NewSurfaceReducer(surfaceID SurfaceID) *SurfaceReducer {
	return &SurfaceReducer{
		SurfaceID: surfaceID,
		State:     SurfaceStateIdle,
	}
}

// ReadOnly reports whether persistent actions (reply, open) are locked.
// Returns true while idle, streaming, aborted, or committed-but-not-yet-registered.
func (r *SurfaceReducer) ReadOnly() bool {
	return r.State != SurfaceStateCommitted || !r.Registered
}

// CanExecuteAction reports whether action a may run right now on this surface.
// Local Action.set (without submit/confirm) is permitted during streaming and after commit; persistent reply/open
// actions are blocked while ReadOnly. Compound or empty actions are always rejected.
func (r *SurfaceReducer) CanExecuteAction(a *Action) bool {
	if a == nil || r.State == SurfaceStateAborted || r.State == SurfaceStateIdle {
		return false
	}
	hasSet := a.Set != nil && len(a.Set.AdditionalProperties) > 0
	kinds := 0
	for _, yes := range []bool{a.Reply != "", a.Open != "", a.Push != nil, a.Pop, hasSet} {
		if yes {
			kinds++
		}
	}
	if kinds != 1 {
		return false
	}
	if hasSet {
		return !a.Submit && a.Confirm == ""
	}
	if a.Submit && a.Reply == "" {
		return false
	}
	if a.Reply != "" || a.Open != "" {
		return !r.ReadOnly()
	}
	// Local page navigation (push/pop) is allowed once committed.
	return r.State == SurfaceStateCommitted
}

// Fallback returns the plain-text fallback declared by surface_begin (or overridden on abort).
func (r *SurfaceReducer) Fallback() string { return r.fallback }

// CommittedView returns the validated View snapshot after surface_commit succeeded, or nil otherwise.
func (r *SurfaceReducer) CommittedView() *View { return r.committed }

// ApplyJSON validates a raw JSONL frame against SurfaceStreamFrame and applies it to the reducer.
func (r *SurfaceReducer) ApplyJSON(raw []byte) error {
	if err := ValidateJSON("SurfaceStreamFrame", raw); err != nil {
		return err
	}
	var frame SurfaceStreamFrame
	if err := json.Unmarshal(raw, &frame); err != nil {
		return err
	}
	return r.Apply(frame)
}

// Apply validates sequencing, identity, and semantics of one stream protocol 2 frame and updates surface state.
func (r *SurfaceReducer) Apply(f SurfaceStreamFrame) error {
	if f.Protocol != SurfaceStreamProtocol {
		return fmt.Errorf("surface stream: protocol must be %d, got %d", SurfaceStreamProtocol, f.Protocol)
	}
	if f.SurfaceID == "" {
		return errors.New("surface stream: surface_id is required")
	}
	if r.SurfaceID == "" {
		r.SurfaceID = f.SurfaceID
	} else if f.SurfaceID != r.SurfaceID {
		return fmt.Errorf("surface stream: surface_id %q does not match %q", f.SurfaceID, r.SurfaceID)
	}
	if f.Seq <= 0 || f.Seq <= r.LastSeq {
		return fmt.Errorf("surface stream: seq %d must be strictly greater than %d", f.Seq, r.LastSeq)
	}

	switch f.Op {
	case SurfaceStreamFrameSurfaceBegin:
		if r.State != SurfaceStateIdle {
			return fmt.Errorf("surface stream: surface_begin not allowed in state %q", r.State)
		}
		if f.UIVersion != 14 {
			return fmt.Errorf("surface stream: ui_version must be 14, got %d", f.UIVersion)
		}
		if strings.TrimSpace(f.Fallback) == "" {
			return errors.New("surface stream: fallback is required")
		}
		if f.DisplayMode != "" && !slices.Contains(ViewDisplayModes, f.DisplayMode) {
			return fmt.Errorf("surface stream: unknown display_mode %q", f.DisplayMode)
		}
		var initModel map[string]any
		if f.Model != nil {
			if err := CheckDataModel(f.Model); err != nil {
				return err
			}
			b, err := json.Marshal(f.Model)
			if err != nil {
				return err
			}
			if err := decodeJSONMap(b, &initModel); err != nil {
				return err
			}
		}
		r.title = f.Title
		r.fallback = f.Fallback
		r.displayMode = f.DisplayMode
		r.model = initModel
		r.sections = nil
		r.State = SurfaceStateStreaming
		r.LastSeq = f.Seq
		return nil

	case SurfaceStreamFramePatchModel:
		if r.State != SurfaceStateStreaming {
			return fmt.Errorf("surface stream: patch_model not allowed in state %q", r.State)
		}
		if f.Patch == nil {
			return errors.New("surface stream: patch_model requires patch")
		}
		patchBytes, err := json.Marshal(f.Patch)
		if err != nil {
			return err
		}
		if err := CheckDataModelJSON(patchBytes); err != nil {
			return err
		}
		var patchMap map[string]any
		if err := decodeJSONMap(patchBytes, &patchMap); err != nil {
			return err
		}
		merged := applyMergePatch(r.model, patchMap)
		mergedBytes, err := json.Marshal(merged)
		if err != nil {
			return err
		}
		if err := CheckDataModelJSON(mergedBytes); err != nil {
			return err
		}
		r.model = merged
		r.LastSeq = f.Seq
		return nil

	case SurfaceStreamFramePatchSection:
		if r.State != SurfaceStateStreaming {
			return fmt.Errorf("surface stream: patch_section not allowed in state %q", r.State)
		}
		if f.SectionKey == "" {
			return errors.New("surface stream: section_key is required")
		}
		idx := r.sectionIndex(f.SectionKey)
		if f.Remove {
			if idx >= 0 {
				r.sections = slices.Delete(r.sections, idx, idx+1)
			}
			r.LastSeq = f.Seq
			return nil
		}
		if idx >= 0 {
			sec := r.sections[idx]
			if f.Title != "" {
				sec.title = f.Title
			}
			if f.Footer != "" {
				sec.footer = f.Footer
			}
			if f.BeforeSection != "" && f.BeforeSection != f.SectionKey {
				if targetIdx := r.sectionIndex(f.BeforeSection); targetIdx >= 0 {
					r.sections = slices.Delete(r.sections, idx, idx+1)
					pos := r.sectionIndex(f.BeforeSection)
					r.sections = slices.Insert(r.sections, pos, sec)
				} else {
					r.sections[idx] = sec
				}
			} else {
				r.sections[idx] = sec
			}
		} else {
			sec := surfaceSection{key: f.SectionKey, title: f.Title, footer: f.Footer}
			if f.BeforeSection != "" {
				if pos := r.sectionIndex(f.BeforeSection); pos >= 0 {
					r.sections = slices.Insert(r.sections, pos, sec)
				} else {
					r.sections = append(r.sections, sec)
				}
			} else {
				r.sections = append(r.sections, sec)
			}
		}
		r.LastSeq = f.Seq
		return nil

	case SurfaceStreamFramePatchItem:
		if r.State != SurfaceStateStreaming {
			return fmt.Errorf("surface stream: patch_item not allowed in state %q", r.State)
		}
		if f.SectionKey == "" || f.ItemKey == "" {
			return errors.New("surface stream: section_key and item_key are required")
		}
		secIdx := r.sectionIndex(f.SectionKey)
		if f.Remove {
			if secIdx >= 0 {
				sec := &r.sections[secIdx]
				if itemIdx := slices.IndexFunc(sec.items, func(c Component) bool { return c.Key == f.ItemKey }); itemIdx >= 0 {
					sec.items = slices.Delete(sec.items, itemIdx, itemIdx+1)
				}
			}
			r.LastSeq = f.Seq
			return nil
		}
		if f.Item == nil {
			return errors.New("surface stream: patch_item requires item unless remove is true")
		}
		item := *f.Item
		if item.Key != "" && item.Key != f.ItemKey {
			return fmt.Errorf("surface stream: item.key %q does not match item_key %q", item.Key, f.ItemKey)
		}
		item.Key = f.ItemKey
		// Validate the atomic component before mutating the surface.
		rawItem, err := json.Marshal(item)
		if err != nil {
			return err
		}
		if err := ValidateJSON("Component", rawItem); err != nil {
			return fmt.Errorf("surface stream: invalid item %q: %w", f.ItemKey, err)
		}
		if secIdx < 0 {
			r.sections = append(r.sections, surfaceSection{key: f.SectionKey})
			secIdx = len(r.sections) - 1
		}
		sec := &r.sections[secIdx]
		itemIdx := slices.IndexFunc(sec.items, func(c Component) bool { return c.Key == f.ItemKey })
		if itemIdx >= 0 {
			sec.items[itemIdx] = item
			if f.BeforeItem != "" && f.BeforeItem != f.ItemKey {
				if targetIdx := slices.IndexFunc(sec.items, func(c Component) bool { return c.Key == f.BeforeItem }); targetIdx >= 0 {
					sec.items = slices.Delete(sec.items, itemIdx, itemIdx+1)
					pos := slices.IndexFunc(sec.items, func(c Component) bool { return c.Key == f.BeforeItem })
					sec.items = slices.Insert(sec.items, pos, item)
				}
			}
		} else if f.BeforeItem != "" {
			if pos := slices.IndexFunc(sec.items, func(c Component) bool { return c.Key == f.BeforeItem }); pos >= 0 {
				sec.items = slices.Insert(sec.items, pos, item)
			} else {
				sec.items = append(sec.items, item)
			}
		} else {
			sec.items = append(sec.items, item)
		}
		r.LastSeq = f.Seq
		return nil

	case SurfaceStreamFrameSurfaceCommit:
		if r.State != SurfaceStateStreaming {
			return fmt.Errorf("surface stream: surface_commit not allowed in state %q", r.State)
		}
		view, err := r.BuildView()
		if err != nil {
			r.abortInternal(f.Seq, err.Error())
			return err
		}
		rawView, err := json.Marshal(view)
		if err != nil {
			r.abortInternal(f.Seq, err.Error())
			return err
		}
		checked, err := ParseAssistantView(rawView)
		if err != nil {
			r.abortInternal(f.Seq, err.Error())
			return err
		}
		r.committed = checked
		r.State = SurfaceStateCommitted
		r.LastSeq = f.Seq
		// Read-only lock lifts only when the authoritative Hub/server marks Registered=true.
		if f.Registered {
			r.Registered = true
			r.ViewKey = f.ViewKey
			r.Version = f.Version
		}
		return nil

	case SurfaceStreamFrameSurfaceAbort:
		if r.State == SurfaceStateCommitted || r.State == SurfaceStateAborted {
			return fmt.Errorf("surface stream: surface_abort not allowed in state %q", r.State)
		}
		if strings.TrimSpace(f.Fallback) != "" {
			r.fallback = f.Fallback
		}
		r.abortInternal(f.Seq, f.Reason)
		return nil

	default:
		return fmt.Errorf("surface stream: unknown op %q", f.Op)
	}
}

// MarkRegistered records authoritative server registration after surface_commit, lifting the read-only lock.
func (r *SurfaceReducer) MarkRegistered(viewKey string, version int64) error {
	if r.State != SurfaceStateCommitted || r.committed == nil {
		return errors.New("surface stream: cannot mark unregistered surface before surface_commit passes")
	}
	if viewKey == "" || version < 1 {
		return errors.New("surface stream: viewKey and positive version are required")
	}
	r.Registered = true
	r.ViewKey = viewKey
	r.Version = version
	return nil
}

// BuildView materializes the current surface state into a wire.View.
func (r *SurfaceReducer) BuildView() (*View, error) {
	v := &View{
		Title:       r.title,
		Fallback:    r.fallback,
		DisplayMode: r.displayMode,
		Sections:    make([]Section, 0, len(r.sections)),
	}
	if len(r.model) > 0 {
		raw, err := json.Marshal(r.model)
		if err != nil {
			return nil, err
		}
		var dm DataModel
		if err := json.Unmarshal(raw, &dm); err != nil {
			return nil, err
		}
		v.Model = &dm
	}
	for _, sec := range r.sections {
		v.Sections = append(v.Sections, Section{
			Key:    sec.key,
			Title:  sec.title,
			Footer: sec.footer,
			Items:  slices.Clone(sec.items),
		})
	}
	return v, nil
}

func (r *SurfaceReducer) abortInternal(seq int64, reason string) {
	r.State = SurfaceStateAborted
	r.Registered = false
	r.committed = nil
	r.AbortReason = reason
	if seq > r.LastSeq {
		r.LastSeq = seq
	}
}

func (r *SurfaceReducer) sectionIndex(key string) int {
	return slices.IndexFunc(r.sections, func(s surfaceSection) bool { return s.key == key })
}

func decodeJSONMap(raw []byte, out *map[string]any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(out)
}

// applyMergePatch applies an RFC 7396 JSON Merge Patch subset: null deletes keys, nested maps merge recursively,
// arrays and primitives replace whole values.
func applyMergePatch(base, patch map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(patch))
	for k, v := range base {
		out[k] = v
	}
	for k, pv := range patch {
		if pv == nil {
			delete(out, k)
			continue
		}
		if pMap, ok := pv.(map[string]any); ok {
			var bMap map[string]any
			if cur, ok := out[k].(map[string]any); ok {
				bMap = cur
			}
			out[k] = applyMergePatch(bMap, pMap)
			continue
		}
		out[k] = pv
	}
	return out
}
