package localext

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type dreamChangeFixture struct {
	t      *testing.T
	dir    string
	ledger string
	now    time.Time
}

func newDreamChangeFixture(t *testing.T) dreamChangeFixture {
	base := t.TempDir()
	return dreamChangeFixture{t: t, dir: filepath.Join(base, "memory"), ledger: filepath.Join(base, "receipts"), now: time.Now()}
}

func (f dreamChangeFixture) read() map[string]any {
	f.t.Helper()
	value, err := DreamMemory(f.dir, memoryOp{Op: "dream-read"})
	if err != nil {
		f.t.Fatal(err)
	}
	return value.(map[string]any)
}

func (f dreamChangeFixture) op(n int, body string) memoryOp {
	f.t.Helper()
	return memoryOp{Op: "dream-apply", OperationID: fmt.Sprintf("%013d-%016x", f.now.UnixMilli(), n),
		Revision: f.read()["revision"].(string), Content: body}
}

func (f dreamChangeFixture) run(op memoryOp, want string) {
	f.t.Helper()
	got, err := RunMemoryDreamChange(f.dir, f.ledger, op, f.now)
	if err != nil || got.State != want {
		f.t.Fatalf("%s = %+v, %v, want %q", op.Op, got, err, want)
	}
}

func (f dreamChangeFixture) undo(apply memoryOp) memoryOp {
	return memoryOp{Op: "dream-undo", OperationID: apply.OperationID}
}

func (f dreamChangeFixture) write(name, text string) {
	f.t.Helper()
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := WriteAtomic(filepath.Join(f.dir, name), []byte(text)); err != nil {
		f.t.Fatal(err)
	}
}

func (f dreamChangeFixture) disk(op memoryOp) dreamDiskChange {
	f.t.Helper()
	memory, err := openDreamDirectory(f.dir, true)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = memory.Close() })
	ledger, err := openDreamDirectory(f.ledger, true)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = ledger.Close() })
	return dreamDiskChange{memory: memory, ledger: ledger, id: op.OperationID}
}

// Publish one half, then let a fresh call rebuild its state from the receipt and the files.
func (f dreamChangeFixture) partial(c dreamDiskChange, r *dreamReceipt, slot int, before dreamFilePair, after *dreamFilePair) {
	f.t.Helper()
	stage := c.stage(slot, r.Phase)
	if after[slot].Content != nil {
		image, err := c.readyStage(stage, dreamFiles[slot].limit, after[slot].text())
		if err != nil {
			f.t.Fatal(err)
		}
		after[slot] = image
	}
	if err := r.save(c.ledger, c.id); err != nil {
		f.t.Fatal(err)
	}
	if err := c.publish(slot, before[slot], after[slot], stage); err != nil {
		f.t.Fatal(err)
	}
}

func TestMemoryDreamChangeApplyUndoAndReplay(t *testing.T) {
	f := newDreamChangeFixture(t)
	if got := f.read(); got["transactional"] != true || got["revision"] == "" || got["index_present"] != false {
		t.Fatalf("absent memory snapshot = %+v", got)
	}
	op := f.op(1, "Keep answers short.")
	resume := f.op(10, "Never accepted.")
	resume.ResumeOnly = true
	f.run(resume, "missing")
	resume.ResumeOnly = false
	f.run(resume, "missing") // A delayed submission cannot start work after recovery settled it.
	f.run(op, "applied")
	receipt, err := os.ReadFile(filepath.Join(f.ledger, op.OperationID+".json"))
	if err != nil || !strings.Contains(string(receipt), `"phase":"applied"`) {
		t.Fatalf("expected the persisted string phase, got %q, %v", receipt, err)
	}
	newRevision := f.read()["revision"]
	f.run(op, "applied")
	resume = op
	resume.ResumeOnly = true
	f.run(resume, "applied")
	got := f.read()
	if got["revision"] != newRevision || got["body"] != op.Content || strings.Count(got["index"].(string), "(dreaming.md)") != 1 {
		t.Fatalf("applied memory snapshot = %+v", got)
	}
	f.run(f.op(2, op.Content), "unchanged")
	f.run(f.undo(op), "undone")
	f.run(f.undo(op), "undone")
	f.run(op, "undone")
	got = f.read()
	if got["note"].(*string) != nil || got["body"] != "" || got["index_present"] != false {
		t.Fatalf("undo did not restore absent files: %+v", got)
	}
}

func TestMemoryDreamResumeOnlyCancelsUnpublishedIntent(t *testing.T) {
	f := newDreamChangeFixture(t)
	op := f.op(11, "Use metric units.")
	disk := f.disk(op)
	r, err := disk.prepareApply(dreamDigest(op.Revision+":"+op.Content), op.Revision, op.Content)
	if err != nil || r.Phase != dreamApplying {
		t.Fatalf("prepare apply = %+v, %v", r, err)
	}
	// The node accepted the intent and durably prepared a file, then stopped before the first publish.
	stage := disk.stage(dreamIndex, r.Phase)
	staged, err := disk.readyStage(stage, dreamIndexLimit, r.Applied[dreamIndex].text())
	if err != nil {
		t.Fatal(err)
	}
	r.Applied[dreamIndex] = staged
	if err := r.save(disk.ledger, disk.id); err != nil {
		t.Fatal(err)
	}
	resume := op
	resume.ResumeOnly = true
	f.run(resume, "missing")
	f.run(op, "missing")
	if got := f.read(); got["body"] != "" || got["index_present"] != false {
		t.Fatalf("recovery started a write after authority was withdrawn: %+v", got)
	}
}

func TestMemoryDreamLostTerminalReceiptRespectsLaterDeletionAndEdit(t *testing.T) {
	for _, scenario := range []string{"delete", "edit"} {
		t.Run(scenario, func(t *testing.T) {
			f := newDreamChangeFixture(t)
			op := f.op(12, "Use metric units.")
			disk := f.disk(op)
			r, err := disk.prepareApply(dreamDigest(op.Revision+":"+op.Content), op.Revision, op.Content)
			if err != nil || r.Phase != dreamApplying {
				t.Fatalf("prepare apply = %+v, %v", r, err)
			}
			f.partial(disk, r, dreamIndex, r.Original, &r.Applied)
			f.partial(disk, r, dreamNote, r.Original, &r.Applied)
			// Stop after both files were published and before persisting the terminal receipt.
			if scenario == "delete" {
				if err := os.Remove(filepath.Join(f.dir, DreamNoteName)); err != nil {
					t.Fatal(err)
				}
			} else {
				f.write(DreamNoteName, "A later user edit.\n")
			}
			resume := op
			resume.ResumeOnly = true
			f.run(resume, "conflict")
			f.run(op, "conflict")
			got := f.read()
			if scenario == "delete" {
				if got["note"].(*string) != nil || got["index_present"] != false {
					t.Fatalf("replay restored a deleted note or left its dangling link: %+v", got)
				}
			} else if got["body"] != "A later user edit." || !memoryIndexHas(got["index"].(string), DreamNoteName) {
				t.Fatalf("replay overwrote the later edit or hid its note: %+v", got)
			}
		})
	}
}

func TestMemoryDreamChangePreservesMetadataAndNewerEdits(t *testing.T) {
	f := newDreamChangeFixture(t)
	const header = "---\nname: My preferences\nowner: custom\n---\n\n"
	f.write(DreamNoteName, header+"Older preference.\n")
	f.write(memoryIndexName, "") // Empty before the change, which differs from an absent file.
	op := f.op(3, "Updated preference.")
	f.run(op, "applied")
	if got := f.read(); *got["note"].(*string) != header+op.Content+"\n" {
		t.Fatalf("frontmatter was replaced: %+v", got)
	}
	f.run(f.undo(op), "undone")
	if got := f.read(); got["index_present"] != true || got["index"] != "" || got["body"] != "Older preference." {
		t.Fatalf("undo did not restore the empty index / previous note: %+v", got)
	}
	op = f.op(4, "Another preference.")
	f.run(op, "applied")
	f.write(DreamNoteName, header+"Later manual edit.\n")
	f.run(f.undo(op), "conflict")
	f.run(f.undo(op), "conflict")
	f.run(op, "applied")
	if got := f.read()["body"]; got != "Later manual edit." {
		t.Fatalf("undo overwrote the newer edit: %q", got)
	}
}

func TestMemoryDreamChangeReconcilesInterruptedApplyAndUndo(t *testing.T) {
	f := newDreamChangeFixture(t)
	op := f.op(5, "Use metric units.")
	disk := f.disk(op)
	r, err := disk.prepareApply(dreamDigest(op.Revision+":"+op.Content), op.Revision, op.Content)
	if err != nil || r.Phase != dreamApplying {
		t.Fatalf("prepare apply = %+v, %v", r, err)
	}
	f.partial(disk, r, dreamIndex, r.Original, &r.Applied)
	resume := op
	resume.ResumeOnly = true
	f.run(resume, "applied")
	r, err = readDreamReceipt(disk.ledger, op.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if err := disk.prepareUndo(r); err != nil || r.Phase != dreamUndoing {
		t.Fatalf("prepare undo = %+v, %v", r, err)
	}
	f.partial(disk, r, dreamNote, r.Applied, &r.Restored)
	f.run(f.undo(op), "undone")
	if got := f.read(); got["body"] != "" || got["index_present"] != false {
		t.Fatalf("interrupted undo left a dangling index or note: %+v", got)
	}
}

func TestMemoryDreamChangeRollsBackOwnedHalfOnConflict(t *testing.T) {
	f := newDreamChangeFixture(t)
	op := f.op(6, "Prefer morning meetings.")
	disk := f.disk(op)
	r, err := disk.prepareApply(dreamDigest(op.Revision+":"+op.Content), op.Revision, op.Content)
	if err != nil || r.Phase != dreamApplying {
		t.Fatalf("prepare apply = %+v, %v", r, err)
	}
	f.partial(disk, r, dreamIndex, r.Original, &r.Applied)
	f.write(DreamNoteName, "A manual note.\n")
	f.run(op, "conflict")
	f.run(op, "conflict")
	if got := f.read(); got["body"] != "A manual note." || got["index_present"] != false {
		t.Fatalf("interrupted apply overwrote a later edit or left the partial index: %+v", got)
	}
}

func TestMemoryDreamChangeInterruptedUndoKeepsLaterIndex(t *testing.T) {
	f := newDreamChangeFixture(t)
	op := f.op(7, "Use Celsius.")
	f.run(op, "applied")
	disk := f.disk(op)
	r, err := readDreamReceipt(disk.ledger, op.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if err := disk.prepareUndo(r); err != nil || r.Phase != dreamUndoing {
		t.Fatalf("prepare undo = %+v, %v", r, err)
	}
	f.partial(disk, r, dreamNote, r.Applied, &r.Restored)
	const newerIndex = "- [My preferences](dreaming.md)\n- [My errands](errands.md)\n"
	f.write(memoryIndexName, newerIndex)
	f.run(f.undo(op), "conflict")
	if got := f.read(); got["body"] != op.Content || got["index"] != newerIndex {
		t.Fatalf("interrupted undo lost the note or the user's later index: %+v", got)
	}
}

func TestMemoryDreamChangeCannotReplayPrunedID(t *testing.T) {
	f := newDreamChangeFixture(t)
	op := f.op(8, "Use local dates.")
	f.run(op, "applied")
	f.now = f.now.Add(dreamReceiptLife + time.Hour)
	f.run(f.undo(op), "missing")            // A fresh undo cannot start once its window has elapsed.
	f.run(f.op(9, op.Content), "unchanged") // The new operation also prunes expired terminal receipts.
	f.run(f.undo(op), "missing")
	f.run(op, "missing")
}

func TestMemoryDreamUndoReceiptSurvivesExpiryBeforePrune(t *testing.T) {
	f := newDreamChangeFixture(t)
	op := f.op(13, "Use local dates.")
	f.run(op, "applied")
	f.now = f.now.Add(dreamReceiptLife - time.Hour)
	f.run(f.undo(op), "undone")
	f.now = f.now.Add(2 * time.Hour)
	f.run(f.undo(op), "undone")
}
