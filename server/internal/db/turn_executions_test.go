package db

import (
	"crypto/sha256"
	"testing"
	"time"
)

func turnResumeTestRow(t *testing.T, d *DB, input string) (TurnExecution, TurnResumeFence) {
	t.Helper()
	ctx := t.Context()
	if err := d.AdoptConversation(ctx, "root-machine", "root-chat", "segment-1", "claude", "source-one"); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte("owner text"))
	if err := d.RecordOwnerTurnInput(ctx, "root-machine", "root-chat", input, 1, hash[:], nil); err != nil {
		t.Fatal(err)
	}
	rows, err := d.RecoverableTurns(ctx, "root-machine", "root-chat", 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("turn rows=%d err=%v", len(rows), err)
	}
	turn := rows[0]
	if ok, err := d.MarkTurnCheckpoint(ctx, turn, 42, "u12#0#42", TurnRecoverable, ""); err != nil || !ok {
		t.Fatalf("checkpoint: ok=%v err=%v", ok, err)
	}
	turn.CheckpointSeq, turn.CheckpointRef, turn.State = 42, "u12#0#42", TurnRecoverable
	fence := TurnResumeFence{
		Machine: turn.Machine, Session: turn.Session, ClientMsgID: input,
		Epoch: 1, SegmentID: turn.SegmentID, SegmentMachine: turn.SegmentMachine, SegmentSession: turn.SegmentSession,
		OwnerGeneration: turn.OwnerGeneration, StopGeneration: turn.StopGeneration,
		CheckpointSeq: 42, CheckpointRef: "u12#0#42",
	}
	return turn, fence
}

func TestTurnResumeClaimOnceAndStop(t *testing.T) {
	d, _ := historyDB(t)
	ctx := t.Context()
	_, fence := turnResumeTestRow(t, d, "owner-1")
	claim, err := d.ClaimTurnResume(ctx, fence, "token-1", time.Minute)
	if err != nil || claim == nil || claim.Reason != TurnClaimOK {
		t.Fatalf("first claim: %+v %v", claim, err)
	}
	if claim.Turn.AutoResumeCount != 1 {
		t.Fatalf("auto resume count = %d", claim.Turn.AutoResumeCount)
	}
	if ok, err := d.TurnResumeDispatchCurrent(ctx, fence, "token-1"); err != nil || !ok {
		t.Fatalf("dispatch fence after claim: %v %v", ok, err)
	}
	again, err := d.ClaimTurnResume(ctx, fence, "token-2", time.Minute)
	if err != nil || again == nil || again.Reason != TurnClaimBudget {
		t.Fatalf("second claim: %+v %v", again, err)
	}
}

func TestTurnResumeNewInputAndStopRevokeClaim(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop bool
	}{{"new input", false}, {"stop", true}} {
		t.Run(tc.name, func(t *testing.T) {
			d, _ := historyDB(t)
			ctx := t.Context()
			turn, fence := turnResumeTestRow(t, d, "owner-1")
			if tc.stop {
				if err := d.RecordTurnStop(ctx, turn.Machine, turn.Session); err != nil {
					t.Fatal(err)
				}
			} else {
				nextHash := sha256.Sum256([]byte("newer"))
				if err := d.RecordOwnerTurnInput(ctx, turn.Machine, turn.Session, "owner-2", 1, nextHash[:], nil); err != nil {
					t.Fatal(err)
				}
			}
			if ok, err := d.TurnResumeDispatchCurrent(ctx, fence, "token-old"); err != nil || ok {
				t.Fatalf("revoked dispatch fence: ok=%v err=%v", ok, err)
			}
			claim, err := d.ClaimTurnResume(ctx, fence, "token-new", time.Minute)
			if err != nil || claim == nil || claim.Reason == TurnClaimOK || !claim.Permanent {
				t.Fatalf("revoked claim: %+v %v", claim, err)
			}
		})
	}
}

func TestTurnResumePendingApprovalWaits(t *testing.T) {
	d, _ := historyDB(t)
	ctx := t.Context()
	_, fence := turnResumeTestRow(t, d, "owner-1")
	_, err := d.pool.Exec(ctx, `INSERT INTO interactions(id,machine_id,session_id,kind,payload,status)
	 VALUES('ix-pending','root-machine','root-chat','permission','{}'::jsonb,'pending')`)
	if err != nil {
		t.Fatal(err)
	}
	claim, err := d.ClaimTurnResume(ctx, fence, "token-1", time.Minute)
	if err != nil || claim == nil || claim.Reason != TurnClaimApproval || claim.Permanent {
		t.Fatalf("approval claim: %+v %v", claim, err)
	}
}

func TestTurnResumeCheckpointRejectsOldGeneration(t *testing.T) {
	d, _ := historyDB(t)
	ctx := t.Context()
	turn, _ := turnResumeTestRow(t, d, "owner-1")
	turn.Epoch = 99
	if ok, err := d.MarkTurnCheckpoint(ctx, turn, 43, "new", TurnRecoverable, ""); err != nil || ok {
		t.Fatalf("stale epoch checkpoint: ok=%v err=%v", ok, err)
	}
}

func TestTurnExecutionExists(t *testing.T) {
	d, _ := historyDB(t)
	ctx := t.Context()
	if ok, err := d.TurnExecutionExists(ctx, "root-machine", "root-chat", "owner-1"); err != nil || ok {
		t.Fatalf("before record: ok=%v err=%v", ok, err)
	}
	turnResumeTestRow(t, d, "owner-1")
	if ok, err := d.TurnExecutionExists(ctx, "root-machine", "root-chat", "owner-1"); err != nil || !ok {
		t.Fatalf("after record: ok=%v err=%v", ok, err)
	}
	if ok, err := d.TurnExecutionExists(ctx, "root-machine", "root-chat", "missing"); err != nil || ok {
		t.Fatalf("missing id: ok=%v err=%v", ok, err)
	}
}

func TestTurnResumeSystemTurnClaimAndOwnerPreempt(t *testing.T) {
	d, _ := historyDB(t)
	ctx := t.Context()
	if err := d.AdoptConversation(ctx, "root-machine", "root-chat", "seg-1", "agy|runtime:antigravity", "h1"); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte("supervise digest"))
	if err := d.RecordSystemTurnInput(ctx, "root-machine", "root-chat", "sys-turn:sup-1", 1, hash[:], nil); err != nil {
		t.Fatal(err)
	}
	rows, err := d.RecoverableTurns(ctx, "root-machine", "root-chat", 10)
	if err != nil || len(rows) != 1 || rows[0].ClientMsgID != "sys-turn:sup-1" {
		t.Fatalf("recoverable system turns = %+v %v", rows, err)
	}
	turn := rows[0]
	if ok, err := d.MarkTurnCheckpoint(ctx, turn, 12, "item#12", TurnRecoverable, ""); err != nil || !ok {
		t.Fatalf("checkpoint: ok=%v err=%v", ok, err)
	}
	fence := TurnResumeFence{
		Machine: turn.Machine, Session: turn.Session, ClientMsgID: turn.ClientMsgID,
		Epoch: turn.Epoch, SegmentID: turn.SegmentID, SegmentMachine: turn.SegmentMachine, SegmentSession: turn.SegmentSession,
		OwnerGeneration: turn.OwnerGeneration, StopGeneration: turn.StopGeneration,
		CheckpointSeq: 12, CheckpointRef: "item#12",
	}
	claim, err := d.ClaimTurnResume(ctx, fence, "tok-sys-1", time.Minute)
	if err != nil || claim == nil || claim.Reason != TurnClaimOK || claim.Turn.AutoResumeCount != 1 {
		t.Fatalf("claim system turn: %+v %v", claim, err)
	}
	// A newer owner message revokes the active system turn claim.
	ownerHash := sha256.Sum256([]byte("new user question"))
	if err := d.RecordOwnerTurnInput(ctx, "root-machine", "root-chat", "owner-new", 1, ownerHash[:], nil); err != nil {
		t.Fatal(err)
	}
	if ok, err := d.TurnResumeDispatchCurrent(ctx, fence, "tok-sys-1"); err != nil || ok {
		t.Fatalf("system claim must be revoked by owner input: ok=%v err=%v", ok, err)
	}
}

func TestTurnResumeSystemTurnDoesNotCancelActiveOwnerTurn(t *testing.T) {
	d, _ := historyDB(t)
	ctx := t.Context()
	owner, fence := turnResumeTestRow(t, d, "owner-1")
	sysHash := sha256.Sum256([]byte("cron tick"))
	if err := d.RecordSystemTurnInput(ctx, owner.Machine, owner.Session, "sys-turn:cron-1", 1, sysHash[:], nil); err != nil {
		t.Fatal(err)
	}
	// The unfinished owner turn must remain the sole latest input and claimable.
	if ok, err := d.TurnExecutionExists(ctx, owner.Machine, owner.Session, "sys-turn:cron-1"); err != nil || ok {
		t.Fatalf("system turn must not supersede active owner turn: ok=%v err=%v", ok, err)
	}
	claim, err := d.ClaimTurnResume(ctx, fence, "tok-owner", time.Minute)
	if err != nil || claim == nil || claim.Reason != TurnClaimOK {
		t.Fatalf("owner turn should remain claimable: %+v %v", claim, err)
	}
	// Once the owner turn settles, a new system turn IS recorded and recoverable.
	if ok, err := d.FinishTurnExecution(ctx, owner.Machine, owner.Session, owner.ClientMsgID, "tok-owner", TurnDone, "answered"); err != nil || !ok {
		t.Fatalf("finish owner turn: ok=%v err=%v", ok, err)
	}
	if err := d.RecordSystemTurnInput(ctx, owner.Machine, owner.Session, "sys-turn:cron-2", 1, sysHash[:], nil); err != nil {
		t.Fatal(err)
	}
	if ok, err := d.TurnExecutionExists(ctx, owner.Machine, owner.Session, "sys-turn:cron-2"); err != nil || !ok {
		t.Fatalf("system turn after settled owner turn should be recorded: ok=%v err=%v", ok, err)
	}
}
