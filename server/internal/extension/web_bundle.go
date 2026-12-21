package extension

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// WebBundleSpec is a page's manifest declaration. The zero value means the field was omitted.
type WebBundleSpec wire.WebBundle

func (b *WebBundleSpec) UnmarshalJSON(raw []byte) error {
	if err := wire.ValidateJSON("StoredWebBundle", raw); err != nil {
		return err
	}
	var spec wire.WebBundle
	if err := json.Unmarshal(raw, &spec); err != nil {
		return err
	}
	entryListed := false
	segments := make(map[string]string)
	var previous string
	var total int64
	for _, file := range spec.Files {
		if file.Path <= previous {
			return errors.New("web_bundle files must have distinct paths in ascending order")
		}
		previous = file.Path
		entryListed = entryListed || file.Path == spec.Entry
		for end := len(file.Path); ; {
			prefix := file.Path[:end]
			folded := strings.ToLower(prefix)
			if first, exists := segments[folded]; exists && first != prefix {
				return fmt.Errorf("web_bundle files use path aliases %q and %q", first, prefix)
			}
			segments[folded] = prefix
			end = strings.LastIndexByte(prefix, '/')
			if end < 0 {
				break
			}
		}
		total += file.Bytes
		if file.Bytes > PackageMost || total > PackageMost {
			return errors.New("web_bundle files exceed the package size limit")
		}
	}
	if !entryListed {
		return errors.New("web_bundle entry must appear in files")
	}
	for action := range spec.ActionMetadata {
		if !slices.Contains(spec.AllowedActions, action) {
			return fmt.Errorf("web_bundle action metadata for undeclared action %q", action)
		}
	}
	*b = WebBundleSpec(spec)
	return nil
}

func (b WebBundleSpec) withinBudget() bool {
	if len(b.Files) > wire.WebBundleFilesMost {
		return false
	}
	var total int64
	for _, file := range b.Files {
		total += file.Bytes
		if file.Bytes > wire.WebBundleFileBytesMost || total > wire.WebBundlePageBytesMost {
			return false
		}
	}
	return true
}

func (m *Manifest) hasOnlyStaticUI() bool {
	items := m.UIs()
	for _, u := range items {
		if u.WebBundle.Tier != wire.WebBundleTierStatic {
			return false
		}
	}
	return len(items) > 0
}

// WebBundleItems returns the declarations from the full manifest in manifest order.
func (m *Manifest) WebBundleItems() []UIItem {
	var out []UIItem
	for _, u := range m.UIs() {
		if u.WebBundle.Tier != "" {
			out = append(out, u)
		}
	}
	return out
}

type webBundleCapability struct {
	Page           extwire.WebBundlePageID                 `json:"page"`
	Tier           wire.WebBundleTier                      `json:"tier"`
	AllowedActions []string                                `json:"allowed_actions,omitempty"`
	AllowedQueries []string                                `json:"allowed_queries,omitempty"`
	ActionMetadata map[string]wire.WebBundleActionMetadata `json:"action_metadata,omitempty"`
}

func (item UIItem) webBundleCapability() webBundleCapability {
	page := webBundleCapability{
		Page: extwire.WebBundlePageID(item.ID), Tier: item.WebBundle.Tier,
		AllowedActions: slices.Clone(item.WebBundle.AllowedActions),
		AllowedQueries: slices.Clone(item.WebBundle.AllowedQueries),
		ActionMetadata: maps.Clone(item.WebBundle.ActionMetadata),
	}
	slices.Sort(page.AllowedActions)
	slices.Sort(page.AllowedQueries)
	maps.DeleteFunc(page.ActionMetadata, func(_ string, metadata wire.WebBundleActionMetadata) bool {
		return metadata == (wire.WebBundleActionMetadata{})
	})
	return page
}

func webBundleCapabilities(manifest *Manifest) []webBundleCapability {
	var pages []webBundleCapability
	for _, item := range manifest.WebBundleItems() {
		pages = append(pages, item.webBundleCapability())
	}
	slices.SortFunc(pages, func(left, right webBundleCapability) int { return cmp.Compare(left.Page, right.Page) })
	return pages
}

func webBundleActionStrength(meta wire.WebBundleActionMetadata) int {
	switch {
	case meta.Verify == wire.WebBundleVerificationBiometric:
		return 4
	case meta.Verify == wire.WebBundleVerificationBiometricOrConfirm:
		return 3
	case meta.Destructive:
		return 2
	case meta.Confirm:
		return 1
	default:
		return 0
	}
}

func expandedWebBundles(old, next *Manifest) []webBundleCapability {
	before := make(map[extwire.WebBundlePageID]webBundleCapability)
	for _, page := range webBundleCapabilities(old) {
		before[page.Page] = page
	}
	var added []webBundleCapability
	for _, page := range webBundleCapabilities(next) {
		if page.Tier != wire.WebBundleTierPrivileged {
			continue
		}
		prior := before[page.Page]
		if prior.Tier == wire.WebBundleTierPrivileged {
			page.AllowedActions = slices.DeleteFunc(page.AllowedActions, func(action string) bool {
				if _, existed := slices.BinarySearch(prior.AllowedActions, action); !existed {
					return false
				}
				return webBundleActionStrength(page.ActionMetadata[action]) >= webBundleActionStrength(prior.ActionMetadata[action])
			})
			page.AllowedQueries = addedWebBundleNames(prior.AllowedQueries, page.AllowedQueries)
			if len(page.AllowedActions) == 0 && len(page.AllowedQueries) == 0 {
				continue
			}
		}
		added = append(added, page)
	}
	return added
}

// WebBundleDir is the package-relative directory of a declared page.
func (u UIItem) WebBundleDir() string {
	return "web/" + string(u.WebBundle.Tier) + "/" + u.ID
}

type webBundleSnapshots map[string]*WebBundleSnapshot

func (s webBundleSnapshots) containsPath(name string) bool {
	if len(s) == 0 {
		return false
	}
	parts := strings.SplitN(name, "/", 4)
	if len(parts) < 4 || parts[0] != "web" {
		return false
	}
	bundle := s[parts[2]]
	return bundle != nil && string(bundle.Tier()) == parts[1]
}

// WebBundleSnapshot contains the exact bytes read, checked and scanned by the manager.
// The file contents and metadata can be shared with review and serving without reopening a pathname.
type WebBundleSnapshot struct {
	contract wire.WebBundle
	data     []sealedWebFile
	scan     staticScanReport
	digest   string
	consent  string
	backend  string
}

func (s *WebBundleSnapshot) ConsentDigest() string    { return s.consent }
func (s *WebBundleSnapshot) Digest() string           { return s.digest }
func (s *WebBundleSnapshot) Tier() wire.WebBundleTier { return s.contract.Tier }
func (s *WebBundleSnapshot) Entry() string            { return s.contract.Entry }
func (s *WebBundleSnapshot) Files() []wire.WebBundleFile {
	return slices.Clone(s.contract.Files)
}

func (s *WebBundleSnapshot) AllowedActions() []string {
	return slices.Clone(s.contract.AllowedActions)
}

func (s *WebBundleSnapshot) AllowedQueries() []string {
	return slices.Clone(s.contract.AllowedQueries)
}

func (s *WebBundleSnapshot) AllowsQuery(name string) bool {
	_, found := slices.BinarySearch(s.contract.AllowedQueries, name)
	return found
}

func (s *WebBundleSnapshot) staticScan() staticScanReport {
	return staticScanReport{Findings: slices.Clone(s.scan.Findings)}
}

// Open is an exact, case-sensitive lookup. Every reader has its own cursor.
func (s *WebBundleSnapshot) Open(name string) (*strings.Reader, bool) {
	i, ok := slices.BinarySearchFunc(s.contract.Files, name, func(file wire.WebBundleFile, name string) int {
		return strings.Compare(file.Path, name)
	})
	if !ok {
		return nil, false
	}
	return strings.NewReader(s.data[i].body), true
}

// WithBackendArtifactDigest binds a privileged page to an independently verified backend artifact.
func (s *WebBundleSnapshot) WithBackendArtifactDigest(digest string) (*WebBundleSnapshot, error) {
	if s.Tier() != wire.WebBundleTierPrivileged || !ValidSHA256(digest) {
		return nil, errors.New("web_bundle backend binding requires a privileged page and a verified SHA-256")
	}
	bound := *s
	bound.backend = digest
	bound.digest = digestWebBundle(bound.contract, digest)
	return &bound, nil
}

func digestWebBundle(contract wire.WebBundle, backend string) string {
	// Keep the digest format independent of extension metadata and future manifest fields.
	data, _ := json.Marshal(struct {
		Tier           wire.WebBundleTier                      `json:"tier"`
		Entry          string                                  `json:"entry"`
		Files          []wire.WebBundleFile                    `json:"files"`
		Actions        []string                                `json:"allowed_actions,omitempty"`
		Queries        []string                                `json:"allowed_queries,omitempty"`
		Backend        string                                  `json:"backend_artifact_digest,omitempty"`
		ActionMetadata map[string]wire.WebBundleActionMetadata `json:"action_metadata,omitempty"`
	}{contract.Tier, contract.Entry, contract.Files, contract.AllowedActions, contract.AllowedQueries, backend, contract.ActionMetadata})
	return fmt.Sprintf("%x", sha256.Sum256(append([]byte("persona:web_bundle:v1\n"), data...)))
}

type webBundleFileChange struct {
	Before wire.WebBundleFile `json:"before"`
	After  wire.WebBundleFile `json:"after"`
}

// webBundleDiff lists file and action changes in ascending path or name order.
type webBundleDiff struct {
	Added          []wire.WebBundleFile  `json:"added,omitempty"`
	Modified       []webBundleFileChange `json:"modified,omitempty"`
	Removed        []wire.WebBundleFile  `json:"removed,omitempty"`
	AddedActions   []string              `json:"added_actions,omitempty"`
	RemovedActions []string              `json:"removed_actions,omitempty"`
	AddedQueries   []string              `json:"added_queries,omitempty"`
	RemovedQueries []string              `json:"removed_queries,omitempty"`
}

func addedWebBundleNames(before, after []string) []string {
	var added []string
	for _, name := range after {
		if _, exists := slices.BinarySearch(before, name); !exists {
			added = append(added, name)
		}
	}
	return added
}

// diffWebBundles compares verified snapshots of the same page. Nil represents an absent page.
func diffWebBundles(prior, next *WebBundleSnapshot) webBundleDiff {
	var before, after wire.WebBundle
	if prior != nil {
		before = prior.contract
	}
	if next != nil {
		after = next.contract
	}
	old := make(map[string]wire.WebBundleFile, len(before.Files))
	for _, f := range before.Files {
		old[f.Path] = f
	}
	var diff webBundleDiff
	for _, f := range after.Files {
		prev, exists := old[f.Path]
		if !exists {
			diff.Added = append(diff.Added, f)
		} else if prev != f {
			diff.Modified = append(diff.Modified, webBundleFileChange{Before: prev, After: f})
		}
		delete(old, f.Path)
	}
	for _, f := range before.Files {
		if _, removed := old[f.Path]; removed {
			diff.Removed = append(diff.Removed, f)
		}
	}
	diff.AddedActions = addedWebBundleNames(before.AllowedActions, after.AllowedActions)
	diff.RemovedActions = addedWebBundleNames(after.AllowedActions, before.AllowedActions)
	diff.AddedQueries = addedWebBundleNames(before.AllowedQueries, after.AllowedQueries)
	diff.RemovedQueries = addedWebBundleNames(after.AllowedQueries, before.AllowedQueries)
	return diff
}

func verifyWebPackage(ctx context.Context, m *Manifest, root, platform string) (webBundleSnapshots, error) {
	return verifyWebPackageFor(ctx, m, root, platform, admitPackage)
}

func verifyWebPackageFor(ctx context.Context, m *Manifest, root, platform string, installed bool) (webBundleSnapshots, error) {
	dirs, err := checkedWebDirs(m, root)
	if err != nil {
		return nil, err
	}
	sealed, err := sealWebBundles(ctx, m, root, platform, dirs, installed)
	if err != nil {
		return nil, err
	}
	if err := scanUndeclaredWebAssets(ctx, m, root, dirs); err != nil {
		return nil, err
	}
	return sealed, nil
}

func sealWebBundles(ctx context.Context, m *Manifest, root, platform string, shells []string, installed bool) (webBundleSnapshots, error) {
	items := m.WebBundleItems()
	if len(items) == 0 {
		return nil, nil
	}
	if root == "" {
		return nil, i18n.Err("extension-web.package_required")
	}
	var total int64
	for _, u := range items {
		dir := u.WebBundleDir()
		for _, shell := range shells {
			if underFoldedPath(dir, shell) || underFoldedPath(shell, dir) {
				return nil, webPackageError("overlapping_shell", dir)
			}
		}
		if m.Runtime.IsDeno() && underFoldedPath(m.Runtime.Source.Bundle, dir) {
			return nil, webPackageError("overlapping_backend", dir)
		}
		for _, f := range u.WebBundle.Files {
			total += f.Bytes
			if total > PackageMost {
				return nil, i18n.Err("extension-source.package_too_big")
			}
		}
	}
	out := make(webBundleSnapshots, len(items))
	var backend string
	for _, u := range items {
		if installed && !u.WebBundle.withinBudget() {
			continue
		}
		s, err := sealWebBundle(ctx, root, u)
		if err != nil {
			return nil, err
		}
		if s.Tier() == wire.WebBundleTierPrivileged {
			if backend == "" {
				backend, err = webBundleBackendDigest(m.Runtime, root, platform)
				if err != nil {
					return nil, err
				}
			}
			s, err = s.WithBackendArtifactDigest(backend)
			if err != nil {
				return nil, err
			}
		}
		out[u.ID] = s
	}
	return out, nil
}

func webBundleBackendDigest(runtime *Runtime, root, platform string) (string, error) {
	if runtime == nil {
		return "", webPackageError("invalid_path", "runtime")
	}
	if runtime.IsDeno() {
		if _, err := CheckSourceBundleIntegrity(root, runtime.Source); err != nil {
			return "", err
		}
		return runtime.Source.SHA256, nil
	}
	name, ok := runtime.Command.For(platform)
	if !ok || !sourcePath(name) {
		return "", webPackageError("invalid_path", name)
	}
	file, err := openUnlinkedPackageFile(root, name)
	if err != nil {
		return "", webPackageError("invalid_path", name)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || !singlePackageLink(file, info) {
		return "", webPackageError("invalid_path", name)
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(file, PackageMost+1))
	if err != nil || n != info.Size() || n > PackageMost {
		return "", webPackageError("file_integrity", name)
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func sealWebBundle(ctx context.Context, root string, item UIItem) (*WebBundleSnapshot, error) {
	dir := item.WebBundleDir()
	if !item.WebBundle.withinBudget() {
		return nil, webPackageError("page_limit", dir)
	}
	base := root
	for part := range strings.SplitSeq(dir, "/") {
		base = filepath.Join(base, part)
		info, err := os.Lstat(base)
		if err != nil {
			return nil, webPackageError("missing_file", dir)
		}
		if !info.IsDir() {
			return nil, webPackageError("invalid_path", dir)
		}
	}
	contract := wire.WebBundle(item.WebBundle)
	contract.Files = slices.Clone(contract.Files)
	page := item.webBundleCapability()
	contract.AllowedActions, contract.ActionMetadata = page.AllowedActions, page.ActionMetadata
	contract.AllowedQueries = page.AllowedQueries
	s := &WebBundleSnapshot{contract: contract, data: make([]sealedWebFile, len(contract.Files))}
	pos := make(map[string]int, len(contract.Files))
	for i, f := range contract.Files {
		pos[f.Path] = i
	}
	found := make([]bool, len(contract.Files))
	err := filepath.WalkDir(base, func(p string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		name := filepath.ToSlash(p[len(base)+1:])
		rel := dir + "/" + name
		if !entry.Type().IsRegular() {
			return webPackageError("invalid_path", rel)
		}
		i, listed := pos[name]
		if !listed {
			return webPackageError("unlisted_file", rel)
		}
		data, err := sealWebFile(root, rel, contract.Files[i])
		if err != nil {
			return err
		}
		s.data[i].body, found[i] = data, true
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i, f := range contract.Files {
		if !found[i] {
			return nil, webPackageError("missing_file", dir+"/"+f.Path)
		}
		file := &s.data[i]
		for _, finding := range scanWebFile(dir, f.Path, file.body, pos) {
			switch {
			case finding.Kind == StaticCrossBundle:
				return nil, webPackageError("cross_bundle", dir+"/"+f.Path)
			case finding.Kind == StaticPrivilegedBridge && s.Tier() == wire.WebBundleTierStatic:
				return nil, webPackageError("static_bridge", dir+"/"+f.Path)
			case finding.Kind == StaticExternalURL:
				return nil, webPackageError("external_url", dir+"/"+f.Path)
			}
			s.scan.Findings = append(s.scan.Findings, finding)
		}
		file.media = sealedWebMediaType(f.Path, file.body)
		if file.media == "" || (f.Path == contract.Entry) != (file.media == "text/html") {
			return nil, webPackageError("unsupported_asset", dir+"/"+f.Path)
		}
	}
	capability, _ := json.Marshal(page)
	s.consent = fmt.Sprintf("%x", sha256.Sum256(append([]byte("persona:web_bundle:consent:v1\n"), capability...)))
	s.digest = digestWebBundle(contract, "")
	return s, nil
}

func sealWebFile(root, rel string, expected wire.WebBundleFile) (string, error) {
	file, err := openUnlinkedPackageFile(root, rel)
	if err != nil {
		return "", webPackageError("invalid_path", rel)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || !singlePackageLink(file, info) {
		return "", webPackageError("invalid_path", rel)
	}
	if info.Size() != expected.Bytes {
		return "", webPackageError("file_integrity", rel)
	}
	var data strings.Builder
	data.Grow(int(expected.Bytes))
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(&data, hash), io.LimitReader(file, expected.Bytes+1))
	if err != nil || n != expected.Bytes || fmt.Sprintf("%x", hash.Sum(nil)) != expected.Sha256 {
		return "", webPackageError("file_integrity", rel)
	}
	return data.String(), nil
}

// underFoldedPath recognizes case aliases on case-insensitive filesystems.
func underFoldedPath(name, dir string) bool {
	name, dir = strings.ToLower(name), strings.ToLower(dir)
	return name == dir || strings.HasPrefix(name, dir+"/")
}

func webTierPath(name string) bool {
	return underFoldedPath(name, "web/static") || underFoldedPath(name, "web/privileged")
}

func webPackageError(kind, name string) error {
	return i18n.Err("extension-web."+kind, i18n.Args{"path": fmt.Sprintf("%q", name)})
}
