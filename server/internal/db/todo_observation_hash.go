package db

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// TodoFreshnessObservation is the non-secret freshness projection returned with an Agent
// material snapshot. Raw signal payloads stay server-side.
type TodoFreshnessObservation struct {
	SourceKind string `json:"source_kind"`
	SourceRef  string `json:"source_ref"`
	// Fingerprint participates in the server-side hash but is deliberately redacted
	// from Agent/tool JSON, matching the journey freshness projection.
	Fingerprint       string    `json:"-"`
	Summary           string    `json:"summary"`
	MaterialChangedAt time.Time `json:"material_changed_at"`
}

// TodoMaterialObservation binds external run/PR/freshness facts to the Agent's material token.
type TodoMaterialObservation struct {
	ExternalRun      *assistantwire.TodoExternalRun      `json:"external_run,omitempty"`
	PRStatus         *assistantwire.TodoJourneyPRStatus  `json:"pr_status,omitempty"`
	OtherPRs         []assistantwire.TodoJourneyPRStatus `json:"other_prs"`
	FreshnessSignals []TodoFreshnessObservation          `json:"freshness_signals"`
}

// Observation projects the snapshot's persisted stage and freshness rows.
func (s *TodoMaterialSnapshot) Observation() (TodoMaterialObservation, error) {
	out := TodoMaterialObservation{OtherPRs: []assistantwire.TodoJourneyPRStatus{}, FreshnessSignals: []TodoFreshnessObservation{}}
	if s == nil {
		return out, nil
	}
	if s.Todo != nil && s.Todo.ExternalRun != nil {
		run := *s.Todo.ExternalRun
		out.ExternalRun = &run
	}
	var stage struct {
		PR              string                                       `json:"pr"`
		PRs             []string                                     `json:"prs"`
		PRStatus        *assistantwire.TodoJourneyPRStatus           `json:"pr_status"`
		EarlierPRStatus map[string]assistantwire.TodoJourneyPRStatus `json:"prs_status"`
	}
	if len(s.Stage) > 0 {
		if err := json.Unmarshal(s.Stage, &stage); err != nil {
			return out, err
		}
	}
	out.PRStatus = stage.PRStatus
	for i := len(stage.PRs) - 1; i >= 0; i-- {
		url := stage.PRs[i]
		if url == stage.PR {
			continue
		}
		if status, ok := stage.EarlierPRStatus[url]; ok {
			out.OtherPRs = append(out.OtherPRs, status)
		}
	}
	for _, signal := range s.FreshnessSignals {
		out.FreshnessSignals = append(out.FreshnessSignals, TodoFreshnessObservation{
			SourceKind: signal.SourceKind, SourceRef: signal.SourceRef, Fingerprint: signal.Fingerprint,
			Summary: signal.Summary, MaterialChangedAt: signal.MaterialChangedAt,
		})
	}
	return out, nil
}

type todoFreshnessHashRecord struct {
	SourceKind        string    `json:"source_kind"`
	SourceRef         string    `json:"source_ref"`
	Fingerprint       string    `json:"fingerprint"`
	Summary           string    `json:"summary"`
	MaterialChangedAt time.Time `json:"material_changed_at"`
}

type todoObservationHashInput struct {
	ExternalRun      *assistantwire.TodoExternalRun      `json:"external_run,omitempty"`
	PRStatus         *assistantwire.TodoJourneyPRStatus  `json:"pr_status,omitempty"`
	OtherPRs         []assistantwire.TodoJourneyPRStatus `json:"other_prs"`
	FreshnessSignals []todoFreshnessHashRecord           `json:"freshness_signals"`
}

// ObservationHash hashes the exact external facts supplied in the snapshot. Ordering of
// OtherPRs is presentation order, so the hash canonicalizes it by URL and observation time.
func TodoObservationHash(observation TodoMaterialObservation) string {
	c := observation
	if c.ExternalRun != nil {
		run := *c.ExternalRun
		run.UpdatedAt = run.UpdatedAt.UTC()
		c.ExternalRun = &run
	}
	c.PRStatus = canonicalObservationPR(c.PRStatus)
	c.OtherPRs = append([]assistantwire.TodoJourneyPRStatus(nil), c.OtherPRs...)
	if c.OtherPRs == nil {
		c.OtherPRs = []assistantwire.TodoJourneyPRStatus{}
	}
	for i := range c.OtherPRs {
		c.OtherPRs[i].CheckedAt = c.OtherPRs[i].CheckedAt.UTC()
	}
	sort.Slice(c.OtherPRs, func(i, j int) bool {
		if c.OtherPRs[i].URL != c.OtherPRs[j].URL {
			return c.OtherPRs[i].URL < c.OtherPRs[j].URL
		}
		return c.OtherPRs[i].CheckedAt.Before(c.OtherPRs[j].CheckedAt)
	})
	c.FreshnessSignals = append([]TodoFreshnessObservation(nil), c.FreshnessSignals...)
	if c.FreshnessSignals == nil {
		c.FreshnessSignals = []TodoFreshnessObservation{}
	}
	for i := range c.FreshnessSignals {
		c.FreshnessSignals[i].MaterialChangedAt = c.FreshnessSignals[i].MaterialChangedAt.UTC()
	}
	sort.Slice(c.FreshnessSignals, func(i, j int) bool {
		a, b := c.FreshnessSignals[i], c.FreshnessSignals[j]
		if a.SourceKind != b.SourceKind {
			return a.SourceKind < b.SourceKind
		}
		return a.SourceRef < b.SourceRef
	})
	hashSignals := make([]todoFreshnessHashRecord, 0, len(c.FreshnessSignals))
	for _, signal := range c.FreshnessSignals {
		hashSignals = append(hashSignals, todoFreshnessHashRecord{
			SourceKind: signal.SourceKind, SourceRef: signal.SourceRef, Fingerprint: signal.Fingerprint,
			Summary: signal.Summary, MaterialChangedAt: signal.MaterialChangedAt,
		})
	}
	raw, _ := json.Marshal(todoObservationHashInput{
		ExternalRun: c.ExternalRun, PRStatus: c.PRStatus, OtherPRs: c.OtherPRs, FreshnessSignals: hashSignals,
	})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func canonicalObservationPR(pr *assistantwire.TodoJourneyPRStatus) *assistantwire.TodoJourneyPRStatus {
	if pr == nil {
		return nil
	}
	copy := *pr
	copy.CheckedAt = copy.CheckedAt.UTC()
	return &copy
}

// FreshnessTimes returns the external observation clocks used by journey staleness.
func (o TodoMaterialObservation) FreshnessTimes() []time.Time {
	out := make([]time.Time, 0, 2+len(o.OtherPRs)+len(o.FreshnessSignals))
	if o.ExternalRun != nil {
		out = append(out, o.ExternalRun.UpdatedAt)
	}
	if o.PRStatus != nil {
		out = append(out, o.PRStatus.CheckedAt)
	}
	for _, pr := range o.OtherPRs {
		out = append(out, pr.CheckedAt)
	}
	for _, signal := range o.FreshnessSignals {
		out = append(out, signal.MaterialChangedAt)
	}
	return out
}

// TodoVisualRevision binds semantic material and the external observations read with it.
func TodoVisualRevision(materialHash, observationHash string) string {
	h := sha256.New()
	_, _ = h.Write([]byte(materialHash))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(observationHash))
	return hex.EncodeToString(h.Sum(nil))
}
