package localext

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
)

const (
	dreamIndex = iota
	dreamNote
	dreamFileCount
)

const (
	dreamIndexLimit   = 24 << 10
	dreamNoteLimit    = 8 << 10
	dreamReceiptLimit = 512 << 10
	dreamReceiptLife  = 45 * 24 * time.Hour
)

var dreamFiles = [dreamFileCount]struct {
	name  string
	limit int64
}{{memoryIndexName, dreamIndexLimit}, {DreamNoteName, dreamNoteLimit}}

var (
	dreamOperationID = lazyre.New(`^[0-9]{13}-[a-fA-F0-9]{16,64}$`)
	errDreamChanged  = errors.New("memory changed during organization")
	errDreamFileKind = errors.New("invalid file for memory organization")
)

type dreamFileImage struct {
	Content *string `json:"content"`
	Stamp   string  `json:"stamp,omitempty"`
}

func (f dreamFileImage) text() string {
	if f.Content == nil {
		return ""
	}
	return *f.Content
}

type dreamFilePair [dreamFileCount]dreamFileImage

func (p dreamFilePair) revision() string {
	return dreamDigest(p[dreamIndex].Stamp + ":" + p[dreamNote].Stamp)
}

func (p dreamFilePair) sameText(other dreamFilePair) bool {
	for i := range p {
		if (p[i].Content == nil) != (other[i].Content == nil) || p[i].text() != other[i].text() {
			return false
		}
	}
	return true
}

func dreamDigest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

type dreamReceiptPhase struct{ word string }

var (
	dreamApplying       = dreamReceiptPhase{"applying"}
	dreamApplied        = dreamReceiptPhase{"applied"}
	dreamUnchanged      = dreamReceiptPhase{"unchanged"}
	dreamApplyCancelled = dreamReceiptPhase{"apply_cancelled"}
	dreamApplyReverting = dreamReceiptPhase{"apply_reverting"}
	dreamApplyConflict  = dreamReceiptPhase{"apply_conflict"}
	dreamUndoing        = dreamReceiptPhase{"undoing"}
	dreamUndone         = dreamReceiptPhase{"undone"}
	dreamUndoReverting  = dreamReceiptPhase{"undo_reverting"}
	dreamUndoConflict   = dreamReceiptPhase{"undo_conflict"}
)

type dreamReceipt struct {
	Phase     dreamReceiptPhase `json:"phase"`
	Directory string            `json:"directory"`
	Request   string            `json:"request"`
	Original  dreamFilePair     `json:"original"`
	Applied   dreamFilePair     `json:"applied"`
	Restored  dreamFilePair     `json:"restored"`
}

func (p dreamReceiptPhase) MarshalJSON() ([]byte, error) { return json.Marshal(p.word) }

func (p *dreamReceiptPhase) UnmarshalJSON(data []byte) error {
	var proposed dreamReceiptPhase
	if err := json.Unmarshal(data, &proposed.word); err != nil {
		return err
	}
	switch proposed {
	case dreamApplying, dreamApplied, dreamUnchanged, dreamApplyCancelled, dreamApplyReverting, dreamApplyConflict,
		dreamUndoing, dreamUndone, dreamUndoReverting, dreamUndoConflict:
		*p = proposed
		return nil
	}
	return errors.New("unknown memory organization receipt phase")
}

func (p dreamReceiptPhase) pending() bool {
	switch p {
	case dreamApplying, dreamApplyReverting, dreamUndoing, dreamUndoReverting:
		return true
	}
	return false
}

func DreamReceiptsDir(personaDir, home, cwd string) string {
	dir := personaDir
	if dir == "" {
		dir = filepath.Join(home, ".persona")
	}
	return filepath.Join(dir, "memory-dream", dreamDigest(MemoryKey(cwd)))
}

func openDreamDirectory(dir string, create bool) (*os.Root, error) {
	if create {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	info, err := os.Lstat(dir)
	if !create && errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errDreamFileKind
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		root.Close()
		return nil, errDreamChanged
	}
	return root, nil
}

func readDreamImage(root *os.Root, name string, limit int64) (dreamFileImage, error) {
	if root == nil {
		return dreamFileImage{}, nil
	}
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return dreamFileImage{}, nil
	}
	if err != nil {
		return dreamFileImage{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return dreamFileImage{}, errDreamFileKind
	}
	f, err := root.Open(name)
	if err != nil {
		return dreamFileImage{}, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return dreamFileImage{}, errDreamChanged
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return dreamFileImage{}, err
	}
	if int64(len(data)) > limit || !utf8.Valid(data) {
		return dreamFileImage{}, errDreamFileKind
	}
	now, err := root.Lstat(name)
	if err != nil || !os.SameFile(info, now) || info.Size() != now.Size() ||
		!info.ModTime().Equal(now.ModTime()) || !fileChangeTime(info).Equal(fileChangeTime(now)) {
		return dreamFileImage{}, errDreamChanged
	}
	text := string(data)
	// Inode and modification time also catch a later edit which put the same text back.
	stamp := dreamDigest(fmt.Sprintf("%d/%d/%d/%s", fileInode(info), info.ModTime().UnixNano(), info.Mode(), text))
	return dreamFileImage{Content: &text, Stamp: stamp}, nil
}

func readDreamPair(root *os.Root) (dreamFilePair, error) {
	var pair dreamFilePair
	for i, f := range dreamFiles {
		image, err := readDreamImage(root, f.name, f.limit)
		if err != nil {
			return dreamFilePair{}, err
		}
		pair[i] = image
	}
	return pair, nil
}

func dreamVisibleBody(raw string) string {
	return readMemoryCardNote(raw).card(DreamNoteName, raw, "").Body
}

func dreamUpdatedPair(before dreamFilePair, body string) (dreamFilePair, error) {
	after := before
	if body == "" || before[dreamNote].Content != nil && dreamVisibleBody(before[dreamNote].text()) == body {
		return after, nil
	}
	if !memoryIndexHas(before[dreamIndex].text(), DreamNoteName) {
		index, err := dreamIndexWithLink(before[dreamIndex].text())
		if err != nil {
			return dreamFilePair{}, err
		}
		after[dreamIndex] = dreamFileImage{Content: &index}
	}
	if before[dreamNote].Content == nil {
		note := DreamNoteHeader + body + "\n"
		after[dreamNote] = dreamFileImage{Content: &note}
		return after, nil
	}
	raw := before[dreamNote].text()
	note := readMemoryCardNote(raw)
	card := note.card(DreamNoteName, raw, "")
	if err := note.apply(assistantwire.MemoryEdit{Body: &body}, card); err != nil {
		return dreamFilePair{}, err
	}
	updated := note.open + note.header + note.close + note.body
	if len(updated) > dreamNoteLimit {
		return dreamFilePair{}, errDreamFileKind
	}
	if updated != raw {
		after[dreamNote] = dreamFileImage{Content: &updated}
	}
	return after, nil
}

func dreamReceiptIssued(id string) (time.Time, bool) {
	if !dreamOperationID.MatchString(id) {
		return time.Time{}, false
	}
	millis, err := strconv.ParseInt(id[:13], 10, 64)
	return time.UnixMilli(millis), err == nil
}

func readDreamReceipt(root *os.Root, id string) (*dreamReceipt, error) {
	entry, err := readDreamImage(root, id+".json", dreamReceiptLimit)
	if err != nil || entry.Content == nil {
		return nil, err
	}
	var receipt dreamReceipt
	if err := json.Unmarshal([]byte(*entry.Content), &receipt); err != nil {
		return nil, err
	}
	return &receipt, nil
}

func syncDreamDirectory(root *os.Root) {
	if dir, err := root.Open("."); err == nil {
		defer dir.Close()
		_ = dir.Sync() // Some node file systems cannot sync directory entries.
	}
}

func writeDreamStage(root *os.Root, name, content string) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(content)
	err = errors.Join(err, file.Sync(), file.Close())
	if err != nil {
		_ = root.Remove(name)
	}
	return err
}

func (r *dreamReceipt) save(root *os.Root, id string) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	temp := id + ".tmp"
	if err := root.Remove(temp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := writeDreamStage(root, temp, string(data)); err != nil {
		return err
	}
	if err := root.Rename(temp, id+".json"); err != nil {
		return err
	}
	syncDreamDirectory(root)
	return nil
}

// Reap old receipts only after their IDs have aged out of admission. A pending receipt is needed to repair the files.
func sweepDreamReceipts(root *os.Root, now time.Time) error {
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		issued, valid := dreamReceiptIssued(id)
		if !ok || !valid {
			continue
		}
		receipt, err := readDreamReceipt(root, id)
		if err != nil {
			return err
		}
		if receipt == nil {
			continue
		}
		if receipt.Phase.pending() {
			return errors.New("another memory organization change is still settling")
		}
		if now.Sub(issued) > dreamReceiptLife {
			if err := root.Remove(entry.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

type dreamChangeResult struct {
	State string `json:"state"`
}

func RunMemoryDreamChange(dir, receiptDir string, a memoryOp, now time.Time) (dreamChangeResult, error) {
	issued, valid := dreamReceiptIssued(a.OperationID)
	if !valid || issued.After(now.Add(24*time.Hour)) {
		return dreamChangeResult{}, errors.New("invalid memory organization operation")
	}
	undo := a.Op == "dream-undo"
	canAdmit := now.Sub(issued) <= dreamReceiptLife
	ledger, err := openDreamDirectory(receiptDir, !undo && canAdmit)
	if err != nil {
		return dreamChangeResult{}, err
	}
	if ledger == nil {
		return dreamChangeResult{State: "missing"}, nil
	}
	defer ledger.Close()
	r, err := readDreamReceipt(ledger, a.OperationID)
	if err != nil {
		return dreamChangeResult{}, err
	}
	if r == nil && (undo || !canAdmit) {
		return dreamChangeResult{State: "missing"}, nil
	}
	body := strings.TrimSpace(strings.ReplaceAll(a.Content, "\r\n", "\n"))
	request := dreamDigest(a.Revision + ":" + body)
	if r != nil {
		if r.Directory != dreamDigest(filepath.Clean(dir)) || !undo && !a.ResumeOnly && r.Request != request {
			return dreamChangeResult{State: "conflict"}, nil
		}
		if state := r.settledState(undo); state != "" {
			return dreamChangeResult{State: state}, nil
		}
		if undo && !canAdmit && r.Phase == dreamApplied {
			return dreamChangeResult{State: "missing"}, nil
		}
	} else if a.ResumeOnly {
		// A delayed normal apply cannot start this operation after recovery found it was never accepted.
		cancelled := dreamReceipt{Phase: dreamApplyCancelled, Request: request, Directory: dreamDigest(filepath.Clean(dir))}
		return dreamChangeResult{State: "missing"}, cancelled.save(ledger, a.OperationID)
	}
	if r == nil && (a.Revision == "" || len(body) > 4000 || !utf8.ValidString(body) || strings.ContainsRune(body, 0)) {
		return dreamChangeResult{}, errors.New("invalid memory organization change")
	}
	root, err := openDreamDirectory(dir, true)
	if err != nil {
		return dreamChangeResult{}, err
	}
	defer root.Close()
	change := dreamDiskChange{memory: root, ledger: ledger, id: a.OperationID}
	if r == nil {
		if err := sweepDreamReceipts(ledger, now); err != nil {
			return dreamChangeResult{}, err
		}
		r, err = change.prepareApply(request, a.Revision, body)
	} else if undo && r.Phase == dreamApplied {
		err = change.prepareUndo(r)
	}
	if err != nil {
		return dreamChangeResult{}, err
	}
	if !undo && a.ResumeOnly && r.Phase == dreamApplying {
		published, err := change.hasPublishedApply(r)
		if err != nil {
			return dreamChangeResult{}, err
		}
		if !published {
			return dreamChangeResult{State: "missing"}, change.finish(r, dreamApplyCancelled)
		}
	}
	if r.Phase.pending() {
		if err := change.settle(r); err != nil {
			return dreamChangeResult{}, err
		}
	}
	return dreamChangeResult{State: r.settledState(undo)}, nil
}

func (r *dreamReceipt) settledState(undo bool) string {
	switch r.Phase {
	case dreamUnchanged:
		return "unchanged"
	case dreamUndone:
		return "undone"
	case dreamApplyCancelled:
		return "missing"
	case dreamApplyConflict:
		return "conflict"
	case dreamApplied:
		if !undo {
			return "applied"
		}
	case dreamUndoConflict, dreamUndoing, dreamUndoReverting:
		if !undo {
			return "applied"
		}
		if r.Phase == dreamUndoConflict {
			return "conflict"
		}
	case dreamApplying, dreamApplyReverting:
		if undo {
			return "missing"
		}
	}
	return ""
}

type dreamDiskChange struct {
	memory *os.Root
	ledger *os.Root
	id     string
}

func (c dreamDiskChange) prepareApply(request, revision, body string) (*dreamReceipt, error) {
	r := &dreamReceipt{Phase: dreamApplyConflict, Request: request, Directory: dreamDigest(filepath.Clean(c.memory.Name()))}
	before, err := readDreamPair(c.memory)
	if err != nil && !dreamConflict(err) {
		return nil, err
	}
	if err == nil && before.revision() == revision {
		after, err := dreamUpdatedPair(before, body)
		if err != nil {
			return nil, err
		}
		r.Phase = dreamUnchanged
		if !before.sameText(after) {
			r.Phase, r.Original, r.Applied = dreamApplying, before, after
		}
	}
	return r, r.save(c.ledger, c.id)
}

func (c dreamDiskChange) prepareUndo(r *dreamReceipt) error {
	before, err := readDreamPair(c.memory)
	if err != nil && !dreamConflict(err) {
		return err
	}
	r.Phase = dreamUndoConflict
	if err == nil && before.revision() == r.Applied.revision() {
		r.Phase, r.Restored = dreamUndoing, r.Original
		for i := range r.Restored {
			if r.Restored[i].Stamp != before[i].Stamp {
				r.Restored[i].Stamp = "" // Restoration uses a new staged file, not the old inode.
			}
		}
	}
	return r.save(c.ledger, c.id)
}

func dreamConflict(err error) bool {
	return errors.Is(err, errDreamChanged) || errors.Is(err, errDreamFileKind) || errors.Is(err, os.ErrExist) || errors.Is(err, ErrNoReplaceRename)
}

func (c dreamDiskChange) hasPublishedApply(r *dreamReceipt) (bool, error) {
	for i, file := range dreamFiles {
		want := r.Applied[i].Stamp
		if want == "" || want == r.Original[i].Stamp {
			continue
		}
		current, err := readDreamImage(c.memory, file.name, file.limit)
		if err != nil && !dreamConflict(err) {
			return false, err
		}
		if current.Stamp == want {
			return true, nil
		}
	}
	return false, nil
}

// The receipt identifies the exact staged files before any publish. After an interruption it can recognize its own
// writes without inferring success from matching text, finish the missing half, or roll back only the half it owns.
func (c dreamDiskChange) settle(r *dreamReceipt) error {
	from, to := &r.Original, &r.Applied
	order := [dreamFileCount]int{dreamIndex, dreamNote}
	mutating, finished, reverting, conflicted := dreamApplying, dreamApplied, dreamApplyReverting, dreamApplyConflict
	if r.Phase == dreamUndoing || r.Phase == dreamUndoReverting {
		from, to = &r.Applied, &r.Restored
		order = [dreamFileCount]int{dreamNote, dreamIndex}
		mutating, finished, reverting, conflicted = dreamUndoing, dreamUndone, dreamUndoReverting, dreamUndoConflict
	}
	if r.Phase != reverting {
		err := c.publishPair(r, *from, to, order, mutating)
		if err != nil && !dreamConflict(err) {
			return err
		}
		if err == nil {
			return c.finish(r, finished)
		}
		r.Phase = reverting
		if err := r.save(c.ledger, c.id); err != nil {
			return err
		}
	}
	for _, i := range order {
		if i == dreamIndex && reverting == dreamApplyReverting {
			keep, err := c.keepLinkForEditedNote(r)
			if err != nil {
				return err
			}
			if keep {
				continue
			}
		}
		if err := c.revert(i, (*from)[i], (*to)[i], mutating, reverting); err != nil && !dreamConflict(err) {
			return err
		}
	}
	return c.finish(r, conflicted)
}

// Do not drop the index entry of a surviving note that the user changed while the operation was unsettled.
func (c dreamDiskChange) keepLinkForEditedNote(r *dreamReceipt) (bool, error) {
	index := r.Applied[dreamIndex].Stamp
	if index == "" || index == r.Original[dreamIndex].Stamp {
		return false, nil
	}
	written, original := r.Applied[dreamNote].Stamp, r.Original[dreamNote].Stamp
	if written == "" || written == original {
		return false, nil
	}
	current, err := readDreamImage(c.memory, DreamNoteName, dreamNoteLimit)
	if dreamConflict(err) {
		info, statErr := c.memory.Lstat(DreamNoteName)
		if errors.Is(statErr, os.ErrNotExist) {
			return false, nil
		}
		return statErr == nil && info.Mode().IsRegular(), statErr
	}
	return current.Content != nil && current.Stamp != written && current.Stamp != original, err
}

func (c dreamDiskChange) publishPair(r *dreamReceipt, from dreamFilePair, to *dreamFilePair, order [dreamFileCount]int, phase dreamReceiptPhase) error {
	for _, i := range order {
		file := dreamFiles[i]
		actual, err := readDreamImage(c.memory, file.name, file.limit)
		if err != nil {
			return err
		}
		target := &(*to)[i]
		stage := c.stage(i, phase)
		if actual.Stamp == target.Stamp && (target.Content == nil || target.Stamp != "") {
			if target.Content == nil && from[i].Content != nil {
				if err := c.verifyStage(i, stage, from[i]); err != nil {
					return err
				}
			}
			continue
		}
		if actual.Stamp != from[i].Stamp {
			return errDreamChanged
		}
		if target.Content != nil && target.Stamp == "" {
			prepared, err := c.readyStage(stage, file.limit, target.text())
			if err != nil {
				return err
			}
			target.Stamp = prepared.Stamp
			if err := r.save(c.ledger, c.id); err != nil {
				return err
			}
		}
		if err := c.publish(i, actual, *target, stage); err != nil {
			return err
		}
	}
	final, err := readDreamPair(c.memory)
	if err == nil && final.revision() != to.revision() {
		return errDreamChanged
	}
	return err
}

func (c dreamDiskChange) stage(i int, phase dreamReceiptPhase) string {
	return fmt.Sprintf(".persona-dream-%s-%d-%s.tmp", c.id, i, phase.word)
}

func (c dreamDiskChange) readyStage(name string, limit int64, content string) (dreamFileImage, error) {
	stage, err := readDreamImage(c.memory, name, limit)
	if err != nil {
		return dreamFileImage{}, err
	}
	if stage.Content != nil {
		if stage.text() == content {
			return stage, nil
		}
		if err := c.memory.Remove(name); err != nil {
			return dreamFileImage{}, err
		}
	}
	if err := writeDreamStage(c.memory, name, content); err != nil {
		return dreamFileImage{}, err
	}
	syncDreamDirectory(c.memory)
	return readDreamImage(c.memory, name, limit)
}

func (c dreamDiskChange) verifyStage(i int, name string, expected dreamFileImage) error {
	stage, err := readDreamImage(c.memory, name, dreamFiles[i].limit)
	if err != nil {
		return err
	}
	if stage.Stamp != expected.Stamp {
		return errDreamChanged
	}
	return nil
}

func (c dreamDiskChange) publish(i int, expected, target dreamFileImage, stage string) error {
	f := dreamFiles[i]
	if err := c.verifyStage(i, stage, target); err != nil {
		return err
	}
	// Direct file writers do not hold memoryMu. Recheck the directory and target immediately before the mutation.
	opened, err := c.memory.Stat(".")
	if err != nil {
		return err
	}
	visible, err := os.Lstat(c.memory.Name())
	if err != nil || !os.SameFile(opened, visible) {
		return errDreamChanged
	}
	current, err := readDreamImage(c.memory, f.name, f.limit)
	if err != nil {
		return err
	}
	if current.Stamp != expected.Stamp {
		return errDreamChanged
	}
	switch {
	case target.Content == nil:
		err = c.memory.Rename(f.name, stage) // Keep proof that this operation removed the file.
	case expected.Content == nil:
		// Consuming the stage and publishing the file are one operation. If the owner deletes the file
		// before a retry, the absent stage witnesses that we must leave the file absent.
		err = rootRenameNoReplace(c.memory, stage, f.name)
	default:
		err = c.memory.Rename(stage, f.name)
	}
	if err == nil {
		syncDreamDirectory(c.memory)
	}
	return err
}

func (c dreamDiskChange) revert(i int, previous, owned dreamFileImage, phase, reverting dreamReceiptPhase) error {
	if previous.Stamp == owned.Stamp || owned.Stamp == "" && owned.Content != nil {
		return nil
	}
	f := dreamFiles[i]
	current, err := readDreamImage(c.memory, f.name, f.limit)
	if err != nil || current.Stamp != owned.Stamp {
		return err // An edit by someone else stays as it is.
	}
	if owned.Content == nil && previous.Content != nil {
		if err := c.verifyStage(i, c.stage(i, phase), previous); err != nil {
			return err
		}
	}
	stage := c.stage(i, reverting)
	if previous.Content != nil {
		previous, err = c.readyStage(stage, f.limit, previous.text())
		if err != nil {
			return err
		}
	}
	return c.publish(i, owned, previous, stage)
}

func (c dreamDiskChange) finish(r *dreamReceipt, phase dreamReceiptPhase) error {
	r.Phase = phase
	if phase != dreamApplied && phase != dreamUndoConflict {
		r.Original, r.Applied, r.Restored = dreamFilePair{}, dreamFilePair{}, dreamFilePair{}
	}
	if err := r.save(c.ledger, c.id); err != nil {
		return err
	}
	for i := range dreamFiles {
		_ = c.memory.Remove(c.stage(i, dreamApplying))
		_ = c.memory.Remove(c.stage(i, dreamUndoing))
		_ = c.memory.Remove(c.stage(i, dreamApplyReverting))
		_ = c.memory.Remove(c.stage(i, dreamUndoReverting))
	}
	return nil
}
