package extension

import (
	"cmp"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// webBundleLineage keeps the identity of each sealed page across manager
// restarts and changes to the rest of the package.
type webBundleLineage struct {
	InstallID extwire.WebBundleInstallID      `json:"install_id,omitempty"`
	Pages     map[string]webBundlePageLineage `json:"pages,omitempty"`
}

type webBundlePageLineage struct {
	Revision    string                   `json:"revision"`
	PriorDigest extwire.PageDigest       `json:"prior_digest,omitempty"`
	Diff        []extwire.PageFileChange `json:"diff"`
	Actions     extwire.PageActionDiff   `json:"actions,omitzero"`
	Queries     extwire.PageActionDiff   `json:"queries,omitzero"`
}

func nextWebBundleLineage(prior *Extension, signedBy string, sealed webBundleSnapshots) webBundleLineage {
	var next webBundleLineage
	if prior != nil && (len(prior.webBundles) != 0 || prior.Record.WebBundleLineage.InstallID != "") {
		next.InstallID = prior.webBundleInstallID()
	}
	if len(sealed) == 0 {
		return next
	}
	if next.InstallID == "" {
		next.InstallID = extwire.WebBundleInstallID(newID())
	}
	next.Pages = make(map[string]webBundlePageLineage, len(sealed))
	for id, after := range sealed {
		var before *WebBundleSnapshot
		if prior != nil {
			before = prior.WebBundleSnapshot(id)
		}
		if before != nil && before.Digest() == after.Digest() && prior.Record.MarketKey == signedBy {
			next.Pages[id] = prior.webBundlePageLineage(id, before)
			continue
		}
		next.Pages[id] = describeWebBundleChange(newID(), before, after)
	}
	return next
}

func (p *Extension) webBundleInstallID() extwire.WebBundleInstallID {
	// Packages installed before page lineage tracking used the registry's installed_at lineage.
	return cmp.Or(p.Record.WebBundleLineage.InstallID, extwire.WebBundleInstallID(p.Record.InstalledAt.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano)))
}

func (p *Extension) webBundlePageLineage(id string, snapshot *WebBundleSnapshot) webBundlePageLineage {
	if since, ok := p.Record.WebBundleLineage.Pages[id]; ok {
		return since
	}
	return describeWebBundleChange("", nil, snapshot)
}

func describeWebBundleChange(revision string, before, after *WebBundleSnapshot) webBundlePageLineage {
	diff := diffWebBundles(before, after)
	out := make([]extwire.PageFileChange, 0, len(diff.Added)+len(diff.Modified)+len(diff.Removed))
	for _, f := range diff.Added {
		out = append(out, extwire.PageFileChange{Path: f.Path, After: extwire.PageDigest(f.Sha256)})
	}
	for _, f := range diff.Modified {
		out = append(out, extwire.PageFileChange{Path: f.After.Path, Before: extwire.PageDigest(f.Before.Sha256), After: extwire.PageDigest(f.After.Sha256)})
	}
	for _, f := range diff.Removed {
		out = append(out, extwire.PageFileChange{Path: f.Path, Before: extwire.PageDigest(f.Sha256)})
	}
	lineage := webBundlePageLineage{Revision: revision, Diff: out,
		Actions: extwire.PageActionDiff{Added: diff.AddedActions, Removed: diff.RemovedActions},
		Queries: extwire.PageActionDiff{Added: diff.AddedQueries, Removed: diff.RemovedQueries},
	}
	if before != nil {
		lineage.PriorDigest = extwire.PageDigest(before.Digest())
	}
	return lineage
}

// WithWebBundleExtension keeps package replacement and owner decisions in
// order. The callback receives the verified state for the exact public ID.
func (r *Registry) WithWebBundleExtension(id string, use func(*Extension) error) error {
	unlock, err := r.beginOperation()
	if err != nil {
		return err
	}
	defer unlock()
	p := r.Snapshot(id)
	if p != nil && p.Record.ID != id {
		p = nil
	}
	return use(p)
}

// WebBundleOwnerSnapshot projects the package verifier's sealed data for the
// Hub to bind to its enrolled owner. It never reopens bundle files.
func (p *Extension) WebBundleOwnerSnapshot(manager, page string, source VerifiedProvenance) *extwire.PageSnapshot {
	s := p.ActiveWebBundle(page)
	if s == nil || !source.Valid() {
		return nil
	}
	lineage := p.webBundlePageLineage(page, s)
	out := &extwire.PageSnapshot{
		Identity: extwire.PageSnapshotIdentity{PageSnapshotRef: extwire.PageSnapshotRef{
			Manager: manager, ExtensionID: wireids.ExtensionID(p.Record.ID), PageID: extwire.WebBundlePageID(page),
		}, InstallID: p.webBundleInstallID()},
		SourceRevision: lineage.Revision, Digest: extwire.PageDigest(s.Digest()), Tier: extwire.WebBundleTier(s.Tier()),
		ConsentDigest: extwire.PageDigest(s.ConsentDigest()), Provenance: source.kind,
		PriorDigest: lineage.PriorDigest,
		Entry:       s.Entry(), BackendArtifactDigest: extwire.PageDigest(s.backend), UpgradeDiff: lineage.Diff, UpgradeActions: lineage.Actions,
		Publisher:      MarketKeyID(p.Record.MarketKey),
		ActionContract: extwire.NewPageActionContract(s.contract.AllowedActions).WithMetadata(s.contract.ActionMetadata),
		AllowedQueries: s.AllowedQueries(), UpgradeQueries: lineage.Queries,
	}
	out.Files = make([]extwire.PageSnapshotFile, 0, len(s.contract.Files))
	for _, f := range s.contract.Files {
		out.Files = append(out.Files, extwire.PageSnapshotFile{Path: f.Path, SHA256: extwire.PageDigest(f.Sha256), Bytes: int(f.Bytes)})
	}
	out.StaticScanSummary.Findings = make([]string, 0, len(s.scan.Findings))
	for _, finding := range s.scan.Findings {
		out.StaticScanSummary.Findings = append(out.StaticScanSummary.Findings, finding.Kind+" ("+finding.Path+")")
	}
	return out
}

func (p *Extension) ActiveWebBundle(page string) *WebBundleSnapshot {
	if p == nil || !p.Record.Enabled || slices.Contains(p.Record.DisabledContributions, ContributionKey("ui", page)) {
		return nil
	}
	return p.verifiedWebBundle(page)
}

func (p *Extension) verifiedWebBundle(page string) *WebBundleSnapshot {
	if p.Problem != "" {
		return nil
	}
	s := p.WebBundleSnapshot(page)
	if s != nil && s.backend != "" && p.Record.Remote != nil {
		// An attached process has no verified backend artifact.
		return nil
	}
	return s
}

// WebBundleInstallation lists the package's sealed versions without establishing owner authority.
func (p *Extension) WebBundleInstallation(id string) extwire.WebBundleInstallation {
	out := extwire.WebBundleInstallation{ExtensionID: wireids.ExtensionID(id)}
	if p == nil {
		return out
	}
	out.InstallID = p.webBundleInstallID()
	out.Pages = make(map[extwire.WebBundlePageID]extwire.WebBundleSourceVersion, len(p.webBundles))
	for page := range p.webBundles {
		if s := p.verifiedWebBundle(page); s != nil {
			out.Pages[extwire.WebBundlePageID(page)] = extwire.WebBundleSourceVersion{
				Digest: extwire.PageDigest(s.Digest()), Revision: p.Record.WebBundleLineage.Pages[page].Revision,
			}
		}
	}
	return out
}

// MatchesWebBundle verifies that a use still addresses the installed
// activation, including when rollback returns to the same bytes.
func (p *Extension) MatchesWebBundle(id extwire.PageSnapshotIdentity, digest extwire.PageDigest, revision string) bool {
	page := string(id.PageID)
	s := p.ActiveWebBundle(page)
	return s != nil && string(id.ExtensionID) == p.Record.ID && id.InstallID == p.webBundleInstallID() &&
		p.Record.WebBundleLineage.Pages[page].Revision == revision && extwire.BoundWebBundleDigest(id, extwire.PageDigest(s.Digest())) == digest
}
