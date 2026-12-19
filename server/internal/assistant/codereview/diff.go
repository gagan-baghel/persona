package codereview

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Budgets for the reviewer's prompt and diff extraction.
const (
	DiffBudget      = 150_000
	FileBudget      = 20_000
	AskBudget       = 6_000
	GitTimeout      = 75 * time.Second
	FindingMaxRunes = 12_000
)

// findingsMarker matches the reviewer's machine-readable count line, <review-findings count="N" blocking="M"/>:
// quotes optional, whitespace flexible. lazyre keeps startup zero-cost.
var findingsMarker = lazyre.New(`<review-findings\s+count\s*=\s*"?([0-9]+)"?\s+blocking\s*=\s*"?([0-9]+)"?\s*/>`)

// ScopeLine names what the review's diff is compared with. It goes into the reviewer's prompt (agents/review),
// model input like the other agents/ prompts, so it is Chinese and not localized.
func ScopeLine(r proto.GitReview) string {
	switch {
	case r.Base.Empty:
		return "空仓库（首次提交前，所有文件都是新增）" // i18n-ignore: the reviewer's prompt, as agents/review.md
	case r.Scope == proto.ReviewUncommitted:
		return "未提交的改动（工作区相对 HEAD）" // i18n-ignore: the reviewer's prompt, as agents/review.md
	case r.Base.Short != "" && strings.TrimSpace(r.Base.Subject) != "":
		return fmt.Sprintf("分支相对默认分支的改动（自 %s「%s」起，含未提交）", r.Base.Short, textfmt.OneLine(strings.TrimSpace(r.Base.Subject))) // i18n-ignore: the reviewer's prompt, as agents/review.md
	default:
		return "分支相对默认分支的改动（含未提交）" // i18n-ignore: the reviewer's prompt, as agents/review.md
	}
}

// RenderDiff renders the review's files as unified-diff-style blocks: files in path order, each line with its
// prefix character, within the budgets. A file that is binary, refused (secrets), or over its share is one line
// instead and spends none of the total budget; once that runs out, the files after it are one lines too, and
// omitted counts them.
func RenderDiff(r proto.GitReview) (out string, omitted int) {
	var b strings.Builder
	spent := 0
	for _, f := range r.Files {
		if reason, one := fileWithoutHunks(f); one {
			fmt.Fprintf(&b, "%s — +%d/−%d 行，diff 略（%s）\n", reviewFilePath(f), f.Added, f.Deleted, reason) // i18n-ignore: the reviewer's prompt, as agents/review.md
			continue
		}
		block := reviewFileBlock(f)
		if len(block) > FileBudget {
			fmt.Fprintf(&b, "%s — +%d/−%d 行，diff 略（太大）\n", reviewFilePath(f), f.Added, f.Deleted) // i18n-ignore: the reviewer's prompt, as agents/review.md
			continue
		}
		if spent+len(block) > DiffBudget {
			omitted++
			fmt.Fprintf(&b, "%s — +%d/−%d 行，diff 略（超总量）\n", reviewFilePath(f), f.Added, f.Deleted) // i18n-ignore: the reviewer's prompt, as agents/review.md
			continue
		}
		spent += len(block)
		b.WriteString(block)
	}
	return b.String(), omitted
}

// fileWithoutHunks reports when a file's diff is omitted (binary, secret-refused, or too large).
func fileWithoutHunks(f proto.GitReviewFile) (reason string, one bool) {
	switch {
	case f.Refused:
		return "含敏感信息，未展示", true // i18n-ignore: the reviewer's prompt, as agents/review.md
	case f.Binary:
		return "二进制文件", true // i18n-ignore: the reviewer's prompt, as agents/review.md
	case f.Big:
		return "太大", true // i18n-ignore: the reviewer's prompt, as agents/review.md
	}
	return "", false
}

// reviewFilePath names a file (a rename names both sides).
func reviewFilePath(f proto.GitReviewFile) string {
	if f.OldPath != "" && f.OldPath != f.Path {
		return f.OldPath + " → " + f.Path
	}
	return f.Path
}

// reviewFileBlock formats one file's hunks as a unified-diff-style block.
func reviewFileBlock(f proto.GitReviewFile) string {
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\n", reviewFilePath(f), f.Path)
	switch f.Status {
	case "added":
		b.WriteString("new file\n")
	case "deleted":
		b.WriteString("deleted file\n")
	case "renamed", "copied":
		fmt.Fprintf(&b, "rename from %s\nrename to %s\n", f.OldPath, f.Path)
	}
	fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", reviewFilePath(f), f.Path)
	for _, h := range f.Hunks {
		old, newLines := 0, 0
		for _, l := range h.Lines {
			switch {
			case strings.HasPrefix(l, "+"):
				newLines++
			case strings.HasPrefix(l, "-"):
				old++
			default:
				old, newLines = old+1, newLines+1
			}
		}
		if h.Header != "" {
			fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@ %s\n", h.OldStart, old, h.NewStart, newLines, h.Header)
		} else {
			fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", h.OldStart, old, h.NewStart, newLines)
		}
		for _, l := range h.Lines {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

// ParseFindings removes every <review-findings count="N" blocking="M"/> marker from text and returns the last
// marker's counts (with count >= blocking). ok is false when no marker was present.
func ParseFindings(text string) (findings string, count, blocking int, ok bool) {
	found := findingsMarker.FindAllStringSubmatch(text, -1)
	findings = strings.TrimSpace(findingsMarker.ReplaceAllString(text, ""))
	if found == nil {
		return findings, 0, 0, false
	}
	last := found[len(found)-1]
	count, _ = strconv.Atoi(last[1])
	blocking, _ = strconv.Atoi(last[2])
	return findings, max(count, blocking), blocking, true
}

// DiffDigest computes a deterministic SHA-256 hex digest of a GitReview's scope, truncation, base, head, and all
// file diffs so uncommitted modifications under the same HeadSHA produce distinct Singleflight keys.
func DiffDigest(r proto.GitReview) string {
	h := sha256.New()
	writeStr := func(s string) {
		fmt.Fprintf(h, "%d:%s\n", len(s), s)
	}
	writeBool := func(v bool) {
		if v {
			_, _ = h.Write([]byte("1\n"))
		} else {
			_, _ = h.Write([]byte("0\n"))
		}
	}
	writeInt := func(v int) {
		fmt.Fprintf(h, "%d\n", v)
	}
	writeStr(r.Scope)
	writeBool(r.Truncated)
	writeStr(r.Base.Hash)
	writeStr(r.Base.Short)
	writeStr(r.Base.Ref)
	writeBool(r.Base.Empty)
	if r.Head != nil {
		writeBool(true)
		writeStr(r.Head.Hash)
		writeStr(r.Head.Short)
		writeStr(r.Head.Branch)
	} else {
		writeBool(false)
	}
	writeInt(len(r.Files))
	for _, f := range r.Files {
		writeStr(f.Path)
		writeStr(f.OldPath)
		writeStr(f.Status)
		writeInt(f.Added)
		writeInt(f.Deleted)
		writeStr(f.Revision)
		writeBool(f.Untracked)
		writeBool(f.Binary)
		writeBool(f.Refused)
		writeBool(f.Big)
		writeInt(len(f.Hunks))
		for _, hk := range f.Hunks {
			writeStr(hk.Header)
			writeInt(hk.OldStart)
			writeInt(hk.NewStart)
			writeInt(len(hk.Lines))
			for _, l := range hk.Lines {
				writeStr(l)
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// BuildKey constructs the canonical cross-path Singleflight deduplication key for one GitReview and reviewer target.
func BuildKey(machineID wireids.MachineID, repoRoot string, rev proto.GitReview, launcher, model, effort, permission string) assistantwire.CodeReviewKey {
	baseSHA := cmp.Or(strings.TrimSpace(rev.Base.Hash), strings.TrimSpace(rev.Base.Short))
	if baseSHA == "" && rev.Base.Empty {
		baseSHA = "empty"
	}
	headSHA := ""
	if rev.Head != nil {
		headSHA = cmp.Or(strings.TrimSpace(rev.Head.Hash), strings.TrimSpace(rev.Head.Short))
	}
	root := cmp.Or(strings.TrimSpace(repoRoot), strings.TrimSpace(rev.Root))
	if root != "" {
		root = proto.NodeClean(root)
	}
	return assistantwire.CodeReviewKey{
		MachineID:  machineID,
		RepoRoot:   root,
		BaseSHA:    baseSHA,
		HeadSHA:    headSHA,
		DiffDigest: DiffDigest(rev),
		Launcher:   strings.TrimSpace(launcher),
		Model:      strings.TrimSpace(model),
		Effort:     strings.TrimSpace(effort),
		Permission: strings.TrimSpace(permission),
	}
}
