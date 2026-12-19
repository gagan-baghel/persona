package freshness

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

type cachedPR struct {
	URL                string     `json:"url"`
	Title              string     `json:"title,omitempty"`
	HeadOID            string     `json:"head_oid,omitempty"`
	BaseOID            string     `json:"base_oid,omitempty"`
	State              string     `json:"state"`
	Draft              bool       `json:"draft"`
	Review             string     `json:"review"`
	ChangesRequestedAt *time.Time `json:"changes_requested_at,omitempty"`
	Checks             string     `json:"checks"`
	Conflicts          bool       `json:"conflicts"`
	CheckedAt          time.Time  `json:"checked_at"`
}

type stageSnapshot struct {
	PRStatus *cachedPR           `json:"pr_status"`
	Earlier  map[string]cachedPR `json:"prs_status"`
}

func sourceSignals(row db.TodoRow, rawStage json.RawMessage, blockers []db.TodoBlockerRow) ([]db.TodoFreshnessSignal, bool, error) {
	var signals []db.TodoFreshnessSignal
	running := false
	if row.ExternalRun != nil {
		signal, err := externalRunSignal(row.ID, *row.ExternalRun)
		if err != nil {
			return nil, false, err
		}
		signals = append(signals, signal)
		running = row.ExternalRun.Status == assistantwire.TodoExternalRunStatusRunning
	}
	prs, err := cachedPRSignals(row.ID, rawStage)
	if err != nil {
		return nil, false, err
	}
	signals = append(signals, prs...)
	for _, blocker := range blockers {
		if blocker.State != db.TodoBlockerStateSatisfied {
			continue
		}
		signal, err := blockerResolvedSignal(blocker)
		if err != nil {
			return nil, false, err
		}
		signals = append(signals, signal)
	}
	slices.SortFunc(signals, func(a, b db.TodoFreshnessSignal) int {
		if byKind := strings.Compare(a.SourceKind, b.SourceKind); byKind != 0 {
			return byKind
		}
		return strings.Compare(a.SourceRef, b.SourceRef)
	})
	return signals, running, nil
}

func externalRunSignal(todoID string, run assistantwire.TodoExternalRun) (db.TodoFreshnessSignal, error) {
	ref := strings.TrimSpace(run.Source) + "/" + strings.TrimSpace(run.RunID.String())
	summary := fmt.Sprintf("External run %s is %s", ref, run.Status)
	if text := strings.TrimSpace(run.Summary); text != "" {
		summary += ": " + text
	}
	material := struct {
		Source  string `json:"source"`
		RunID   string `json:"run_id"`
		Status  string `json:"status"`
		Summary string `json:"summary,omitempty"`
		URL     string `json:"url,omitempty"`
	}{run.Source, run.RunID.String(), string(run.Status), run.Summary, run.URL}
	payload := map[string]any{"source": run.Source, "run_id": run.RunID.String(), "status": run.Status,
		"summary": run.Summary, "url": run.URL, "updated_at": run.UpdatedAt.UTC()}
	return makeSignal(todoID, db.TodoFreshnessSourceExternalRun, ref, summary, run.UpdatedAt, material, payload)
}

func externalRunDone(row db.TodoRow) bool {
	return row.ExternalRun != nil && row.ExternalRun.Status == assistantwire.TodoExternalRunStatusDone
}

func cachedPRSignals(todoID string, raw json.RawMessage) ([]db.TodoFreshnessSignal, error) {
	var stage stageSnapshot
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &stage); err != nil {
			return nil, fmt.Errorf("cached PR stage: %w", err)
		}
	}
	all := map[string]cachedPR{}
	for url, pr := range stage.Earlier {
		all[url] = pr
	}
	if stage.PRStatus != nil {
		all[stage.PRStatus.URL] = *stage.PRStatus
	}
	urls := make([]string, 0, len(all))
	for url := range all {
		urls = append(urls, url)
	}
	slices.Sort(urls)
	out := make([]db.TodoFreshnessSignal, 0, len(urls))
	for _, url := range urls {
		pr := all[url]
		if strings.TrimSpace(pr.URL) == "" {
			pr.URL = url
		}
		pr.URL = strings.TrimSpace(pr.URL)
		if pr.URL == "" || pr.CheckedAt.IsZero() {
			continue // blank URLs and old caches without a source timestamp are not evidence of current progress.
		}
		summary := fmt.Sprintf("PR %s is %s; checks %s; review %s", pr.URL, emptyAs(pr.State, "unknown"),
			emptyAs(pr.Checks, "unknown"), emptyAs(pr.Review, "none"))
		payload := map[string]any{"url": pr.URL, "title": pr.Title, "head_oid": pr.HeadOID, "base_oid": pr.BaseOID,
			"state": pr.State, "draft": pr.Draft, "review": pr.Review, "checks": pr.Checks,
			"conflicts": pr.Conflicts, "checked_at": pr.CheckedAt.UTC(), "changes_requested_at": pr.ChangesRequestedAt}
		material := maps.Clone(payload)
		delete(material, "checked_at") // a newer poll of identical facts is not a material change.
		signal, err := makeSignal(todoID, db.TodoFreshnessSourcePRStatus, strings.TrimSpace(pr.URL), summary, pr.CheckedAt, material, payload)
		if err != nil {
			return nil, err
		}
		out = append(out, signal)
	}
	return out, nil
}

func blockerResolvedSignal(row db.TodoBlockerRow) (db.TodoFreshnessSignal, error) {
	at := row.ResolvedAt
	if at == nil {
		at = row.ObservedAt
	}
	if at == nil {
		return db.TodoFreshnessSignal{}, fmt.Errorf("satisfied blocker %s has no observation time", row.ID)
	}
	material := struct {
		ID         string     `json:"id"`
		Kind       string     `json:"kind"`
		TargetRef  string     `json:"target_ref"`
		EdgeEpoch  int64      `json:"edge_epoch"`
		ResolvedAt *time.Time `json:"resolved_at,omitempty"`
	}{row.ID, row.Kind, row.TargetRef, row.EdgeEpoch, row.ResolvedAt}
	payload := map[string]any{"blocker_id": row.ID, "kind": row.Kind, "target_ref": row.TargetRef,
		"state": row.State, "edge_epoch": row.EdgeEpoch, "resolved_at": row.ResolvedAt}
	summary := fmt.Sprintf("Blocker %s on %s was resolved; this is recovery progress, not completion evidence", row.Kind, row.TargetRef)
	return makeSignal(row.TodoID, db.TodoFreshnessSourceBlockerResolved, row.ID, summary, *at, material, payload)
}

func machineOnlineSignal(todoID, machineID string, connectedAt time.Time) (db.TodoFreshnessSignal, error) {
	material := struct {
		MachineID  string    `json:"machine_id"`
		Online     bool      `json:"online"`
		Connection time.Time `json:"connection"`
	}{machineID, true, connectedAt.UTC()}
	payload := map[string]any{"machine_id": machineID, "online": true, "connected_at": connectedAt.UTC()}
	summary := fmt.Sprintf("Machine %s is online; this is recovery progress, not completion evidence", machineID)
	return makeSignal(todoID, db.TodoFreshnessSourceMachineOnline, machineID, summary, connectedAt, material, payload)
}

func makeSignal(todoID, kind, ref, summary string, observedAt time.Time, material any, payload map[string]any) (db.TodoFreshnessSignal, error) {
	if todoID == "" || kind == "" || strings.TrimSpace(ref) == "" || observedAt.IsZero() {
		return db.TodoFreshnessSignal{}, fmt.Errorf("invalid freshness source %s/%s", kind, ref)
	}
	rawMaterial, err := json.Marshal(material)
	if err != nil {
		return db.TodoFreshnessSignal{}, err
	}
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return db.TodoFreshnessSignal{}, err
	}
	digest := sha256.Sum256(rawMaterial)
	return db.TodoFreshnessSignal{TodoID: todoID, SourceKind: kind, SourceRef: strings.TrimSpace(ref), Fingerprint: hex.EncodeToString(digest[:]),
		Summary: summary, ObservedAt: observedAt.UTC(), MaterialChangedAt: observedAt.UTC(), Payload: rawPayload}, nil
}

func emptyAs(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
