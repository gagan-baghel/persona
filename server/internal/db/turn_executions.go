package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Turn execution states. Only recoverable rows with a verified transcript
// boundary and a live claim may be dispatched as an automatic continuation.
const (
	TurnPending     = "pending"
	TurnRunning     = "running"
	TurnRecoverable = "recoverable"
	TurnResuming    = "resuming"
	TurnDone        = "done"
	TurnNeedsManual = "needs_manual"
	TurnCancelled   = "cancelled"
)

// TurnExecution is the durable owner-turn control record. It contains no
// message text, credentials or model response.
type TurnExecution struct {
	Machine, Session, ClientMsgID  string
	Epoch                          int64
	SegmentID                      string
	SegmentMachine, SegmentSession string
	OwnerGeneration                int64
	OwnerTextHash                  []byte
	StopGeneration                 int64
	InputSeq, CheckpointSeq        int64
	CheckpointRef                  string
	ConfigFingerprint              []byte
	State, Reason                  string
	Attempt, AutoResumeCount       int
	ClaimToken                     string
	ClaimExpiresAt                 *time.Time
	CreatedAt, UpdatedAt           time.Time
	DispatchedAt, FinishedAt       *time.Time
}

// TurnResumeFence is supplied by the manager after it verifies the active
// segment and transcript. The claim compares every value with the row and the
// conversation's current control state.
type TurnResumeFence struct {
	Machine, Session, ClientMsgID  string
	Epoch                          int64
	SegmentID                      string
	SegmentMachine, SegmentSession string
	OwnerGeneration                int64
	StopGeneration                 int64
	CheckpointSeq                  int64
	CheckpointRef                  string
}

// TurnResumeClaim is a claimed one-shot continuation. Reason is nonempty when
// the row was not claimed; Permanent says the turn was settled as cancelled or
// needs_manual and should not be scanned again.
type TurnResumeClaim struct {
	Turn      *TurnExecution
	Reason    string
	Permanent bool
}

const (
	TurnClaimOK           = ""
	TurnClaimNewInput     = "newer owner or queued input"
	TurnClaimStop         = "stop generation changed"
	TurnClaimEpoch        = "conversation epoch or active segment changed"
	TurnClaimInputPending = "an earlier input delivery is unresolved"
	TurnClaimApproval     = "an approval is still pending"
	TurnClaimBudget       = "automatic resume budget exhausted"
	TurnClaimNotReady     = "turn is not waiting for recovery"
	TurnClaimNoCheckpoint = "verified transcript checkpoint missing"
)

func scanTurnExecution(row pgx.Row) (*TurnExecution, error) {
	var t TurnExecution
	err := row.Scan(&t.Machine, &t.Session, &t.ClientMsgID, &t.Epoch, &t.SegmentID,
		&t.SegmentMachine, &t.SegmentSession, &t.OwnerGeneration, &t.OwnerTextHash, &t.StopGeneration,
		&t.InputSeq, &t.CheckpointSeq, &t.CheckpointRef, &t.ConfigFingerprint,
		&t.State, &t.Reason, &t.Attempt, &t.AutoResumeCount, &t.ClaimToken,
		&t.ClaimExpiresAt, &t.CreatedAt, &t.UpdatedAt, &t.DispatchedAt, &t.FinishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &t, err
}

const turnExecutionColumns = `logical_machine,logical_session,client_msg_id,epoch,segment_id,
 segment_machine,segment_session,owner_generation,owner_text_hash,stop_generation,input_seq,checkpoint_seq,
 checkpoint_ref,config_fingerprint,state,reason,attempt,auto_resume_count,claim_token,
 claim_expires_at,created_at,updated_at,dispatched_at,finished_at`

// RecordOwnerTurnInput durably vouches for one authenticated owner input.
// Retrying the same message ID does not advance the generation or reset a
// terminal/recovery state. A different ID supersedes earlier unfinished turns.
func (d *DB) RecordOwnerTurnInput(ctx context.Context, machine, session, clientMsgID string, epoch int64, textHash, configHash []byte) error {
	return d.recordTurnInput(ctx, machine, session, clientMsgID, epoch, textHash, configHash, false)
}

// RecordSystemTurnInput durably vouches for one manager-initiated turn
// (supervision, scheduled run, inbox auto-processing, or inter-conversation
// relay). It supersedes earlier unfinished system turns, but never cancels an
// unfinished foreground owner turn waiting to settle or recover.
func (d *DB) RecordSystemTurnInput(ctx context.Context, machine, session, clientMsgID string, epoch int64, textHash, configHash []byte) error {
	return d.recordTurnInput(ctx, machine, session, clientMsgID, epoch, textHash, configHash, true)
}

func (d *DB) recordTurnInput(ctx context.Context, machine, session, clientMsgID string, epoch int64, textHash, configHash []byte, system bool) error {
	if machine == "" || session == "" || clientMsgID == "" || epoch <= 0 {
		return nil // first starts and unlogged callers are outside this ledger
	}
	return conversationTransaction(ctx, d, func(ctx context.Context, tx pgx.Tx) error {
		var currentEpoch int64
		var deleted bool
		err := tx.QueryRow(ctx, `SELECT epoch,deleted_at IS NOT NULL FROM logical_conversations
		 WHERE machine_id=$1 AND session_id=$2 FOR UPDATE`, machine, session).Scan(&currentEpoch, &deleted)
		if errors.Is(err, pgx.ErrNoRows) || deleted || currentEpoch != epoch {
			return nil
		}
		if err != nil {
			return err
		}
		var previousGeneration int64
		err = tx.QueryRow(ctx, `SELECT owner_generation FROM conversation_turn_executions
		 WHERE logical_machine=$1 AND logical_session=$2 AND client_msg_id=$3`, machine, session, clientMsgID).Scan(&previousGeneration)
		if err == nil {
			return nil // a delayed retry of an older message never supersedes a newer turn
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if system {
			var activeOwner bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(
			  SELECT 1 FROM conversation_turn_executions
			  WHERE logical_machine=$1 AND logical_session=$2
			    AND client_msg_id NOT LIKE 'sys-turn:%'
			    AND state IN ('pending','running','recoverable','resuming'))`, machine, session).Scan(&activeOwner); err != nil {
				return err
			}
			if activeOwner {
				return nil // never let a background/system delivery cancel an unfinished owner turn
			}
		}
		var generation, stopGeneration int64
		var latest string
		err = tx.QueryRow(ctx, `INSERT INTO conversation_turn_controls(logical_machine,logical_session)
		 VALUES($1,$2) ON CONFLICT(logical_machine,logical_session) DO UPDATE SET updated_at=now()
		 RETURNING owner_generation,stop_generation,latest_owner_input`, machine, session).Scan(&generation, &stopGeneration, &latest)
		if err != nil {
			return err
		}
		if latest != clientMsgID {
			if _, err := tx.Exec(ctx, `UPDATE conversation_turn_controls
			 SET owner_generation=owner_generation+1,latest_owner_input=$3,updated_at=now()
			 WHERE logical_machine=$1 AND logical_session=$2`, machine, session, clientMsgID); err != nil {
				return err
			}
			generation++
			if _, err := tx.Exec(ctx, `UPDATE conversation_turn_executions
			 SET state='cancelled',reason=$4,claim_token='',claim_expires_at=NULL,updated_at=now(),finished_at=now()
			 WHERE logical_machine=$1 AND logical_session=$2 AND client_msg_id<>$3
			   AND state IN ('pending','running','recoverable','resuming')`, machine, session, clientMsgID, TurnClaimNewInput); err != nil {
				return err
			}
		}
		var segmentID, segmentMachine, segmentSession string
		if err := tx.QueryRow(ctx, `SELECT id,machine_id,session_id FROM conversation_segments
		 WHERE logical_machine=$1 AND logical_session=$2 AND state='active'`, machine, session).
			Scan(&segmentID, &segmentMachine, &segmentSession); err != nil {
			return err
		}
		var inputSeq int64
		if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT position FROM conversation_inputs
		 WHERE logical_machine=$1 AND logical_session=$2 AND client_msg_id=$3),0)`, machine, session, clientMsgID).Scan(&inputSeq); err != nil {
			return err
		}
		if len(textHash) != 32 {
			textHash = []byte{}
		}
		if len(configHash) != 32 {
			configHash = []byte{}
		}
		_, err = tx.Exec(ctx, `INSERT INTO conversation_turn_executions(
		  logical_machine,logical_session,client_msg_id,epoch,segment_id,segment_machine,segment_session,
		  owner_generation,owner_text_hash,stop_generation,input_seq,config_fingerprint)
		 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		 ON CONFLICT(logical_machine,logical_session,client_msg_id) DO UPDATE SET updated_at=now()`,
			machine, session, clientMsgID, epoch, segmentID, segmentMachine, segmentSession, generation, textHash, stopGeneration, inputSeq, configHash)
		return err
	})
}

// TurnExecutionExists reports whether one durable owner-turn row was recorded.
func (d *DB) TurnExecutionExists(ctx context.Context, machine, session, clientMsgID string) (bool, error) {
	var ok bool
	err := d.pool.QueryRow(ctx, `SELECT EXISTS(
	  SELECT 1 FROM conversation_turn_executions
	  WHERE logical_machine=$1 AND logical_session=$2 AND client_msg_id=$3)`,
		machine, session, clientMsgID).Scan(&ok)
	return ok, err
}

// RecordTurnStop invalidates every unfinished continuation before the manager
// forwards a Stop. The node's own StopCause remains a second, independent fence.
func (d *DB) RecordTurnStop(ctx context.Context, machine, session string) error {
	if machine == "" || session == "" {
		return nil
	}
	return conversationTransaction(ctx, d, func(ctx context.Context, tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM logical_conversations
		 WHERE machine_id=$1 AND session_id=$2 AND deleted_at IS NULL FOR UPDATE)`, machine, session).Scan(&exists); err != nil || !exists {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO conversation_turn_controls(logical_machine,logical_session,stop_generation)
		 VALUES($1,$2,1) ON CONFLICT(logical_machine,logical_session)
		 DO UPDATE SET stop_generation=conversation_turn_controls.stop_generation+1,updated_at=now()`, machine, session); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE conversation_turn_executions
		 SET state='cancelled',reason=$3,claim_token='',claim_expires_at=NULL,updated_at=now(),finished_at=now()
		 WHERE logical_machine=$1 AND logical_session=$2 AND state IN ('pending','running','recoverable','resuming')`,
			machine, session, TurnClaimStop)
		return err
	})
}

// MarkTurnRunning records the first accepted dispatch. It is intentionally
// separate from checkpoint verification: a send receipt does not prove that
// the model completed a step.
func (d *DB) MarkTurnRunning(ctx context.Context, machine, session, input string, epoch int64) error {
	_, err := d.pool.Exec(ctx, `UPDATE conversation_turn_executions
	 SET state=CASE WHEN state='resuming' THEN state ELSE 'running' END,
	     attempt=attempt+1,dispatched_at=COALESCE(dispatched_at,now()),updated_at=now()
	 WHERE logical_machine=$1 AND logical_session=$2 AND client_msg_id=$3 AND epoch=$4
	   AND state IN ('pending','running')`, machine, session, input, epoch)
	return err
}

// MarkTurnCheckpoint saves the last verified complete transcript boundary and
// moves a live turn to recoverable only when asked by the startup verifier.
func (d *DB) MarkTurnCheckpoint(ctx context.Context, t TurnExecution, seq int64, ref, state, reason string) (bool, error) {
	if seq <= 0 || ref == "" {
		return false, errors.New("invalid turn checkpoint")
	}
	tag, err := d.pool.Exec(ctx, `UPDATE conversation_turn_executions
	 SET checkpoint_seq=$5,checkpoint_ref=$6,state=$7,reason=$8,updated_at=now(),
	     finished_at=CASE WHEN $7 IN ('done','needs_manual','cancelled') THEN now() ELSE finished_at END,
	     claim_token=CASE WHEN $7='resuming' THEN claim_token ELSE '' END,
	     claim_expires_at=CASE WHEN $7='resuming' THEN claim_expires_at ELSE NULL END
	 WHERE logical_machine=$1 AND logical_session=$2 AND client_msg_id=$3 AND epoch=$4
	   AND segment_id=$9 AND owner_generation=$10 AND stop_generation=$11
	   AND state IN ('pending','running','recoverable') AND checkpoint_seq <= $5`,
		t.Machine, t.Session, t.ClientMsgID, t.Epoch, seq, ref, state, reason,
		t.SegmentID, t.OwnerGeneration, t.StopGeneration)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// RecoverableTurns returns unfinished rows for one logical conversation or,
// when machine is empty, all active rows. The caller still verifies each row's
// epoch, process and transcript before claiming it.
func (d *DB) RecoverableTurns(ctx context.Context, machine, session string, limit int) ([]TurnExecution, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	query := `SELECT ` + turnExecutionColumns + ` FROM conversation_turn_executions
	 WHERE state IN ('pending','running','recoverable','resuming')`
	args := []any{}
	if machine != "" {
		args = append(args, machine)
		query += fmt.Sprintf(` AND logical_machine=$%d`, len(args))
	}
	if session != "" {
		args = append(args, session)
		query += fmt.Sprintf(` AND logical_session=$%d`, len(args))
	}
	args = append(args, limit)
	query += fmt.Sprintf(` ORDER BY updated_at LIMIT $%d`, len(args))
	rows, err := d.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TurnExecution
	for rows.Next() {
		t, err := scanTurnExecution(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// ConversationTurnControls returns the durable latest-input and Stop fences.
func (d *DB) ConversationTurnControls(ctx context.Context, machine, session string) (ownerGen, stopGen int64, latest string, err error) {
	err = d.pool.QueryRow(ctx, `SELECT owner_generation,stop_generation,latest_owner_input
	 FROM conversation_turn_controls WHERE logical_machine=$1 AND logical_session=$2`, machine, session).
		Scan(&ownerGen, &stopGen, &latest)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, "", nil
	}
	return
}

// ClaimTurnResume atomically consumes the one automatic continuation budget.
// The conversation root and turn row are locked for the check and update; no
// transaction is held across the node RPC.
func (d *DB) ClaimTurnResume(ctx context.Context, f TurnResumeFence, token string, ttl time.Duration) (*TurnResumeClaim, error) {
	if token == "" || f.Epoch <= 0 || f.SegmentID == "" || f.CheckpointRef == "" {
		return nil, errors.New("incomplete resume claim")
	}
	var result *TurnResumeClaim
	err := conversationTransaction(ctx, d, func(ctx context.Context, tx pgx.Tx) error {
		var epoch, ownerGen, stopGen int64
		var deleted bool
		err := tx.QueryRow(ctx, `SELECT c.epoch,c.deleted_at IS NOT NULL,
		  COALESCE(k.owner_generation,0),COALESCE(k.stop_generation,0)
		  FROM logical_conversations c LEFT JOIN conversation_turn_controls k
		    ON k.logical_machine=c.machine_id AND k.logical_session=c.session_id
		  WHERE c.machine_id=$1 AND c.session_id=$2 FOR UPDATE OF c`, f.Machine, f.Session).
			Scan(&epoch, &deleted, &ownerGen, &stopGen)
		if errors.Is(err, pgx.ErrNoRows) || deleted {
			result = &TurnResumeClaim{Reason: TurnClaimEpoch, Permanent: true}
			return nil
		}
		if err != nil {
			return err
		}
		row, err := scanTurnExecution(tx.QueryRow(ctx, `SELECT `+turnExecutionColumns+`
		  FROM conversation_turn_executions
		  WHERE logical_machine=$1 AND logical_session=$2 AND client_msg_id=$3 FOR UPDATE`,
			f.Machine, f.Session, f.ClientMsgID))
		if err != nil {
			return err
		}
		decline := func(reason string, terminal string) error {
			result = &TurnResumeClaim{Turn: row, Reason: reason, Permanent: terminal != ""}
			if terminal != "" {
				_, err = tx.Exec(ctx, `UPDATE conversation_turn_executions
				 SET state=$4,reason=$5,claim_token='',claim_expires_at=NULL,updated_at=now(),finished_at=now()
				 WHERE logical_machine=$1 AND logical_session=$2 AND client_msg_id=$3`,
					f.Machine, f.Session, f.ClientMsgID, terminal, reason)
			}
			return err
		}
		if row == nil {
			result = &TurnResumeClaim{Reason: TurnClaimNotReady}
			return nil
		}
		if epoch != f.Epoch || row.Epoch != f.Epoch || row.SegmentID != f.SegmentID {
			return decline(TurnClaimEpoch, TurnCancelled)
		}
		if stopGen != f.StopGeneration || row.StopGeneration != stopGen || row.State == TurnCancelled && row.Reason == TurnClaimStop {
			return decline(TurnClaimStop, TurnCancelled)
		}
		if ownerGen != f.OwnerGeneration || row.OwnerGeneration != ownerGen {
			return decline(TurnClaimNewInput, TurnCancelled)
		}
		if row.State == TurnResuming {
			// The one automatic attempt has already been consumed, including when
			// its sender crashed before a conclusive dispatch receipt. A second
			// send could duplicate the continuation or an external effect.
			return decline(TurnClaimBudget, TurnNeedsManual)
		}
		if row.State == TurnCancelled || row.State == TurnDone || row.State == TurnNeedsManual {
			result = &TurnResumeClaim{Turn: row, Reason: row.Reason, Permanent: true}
			return nil
		}
		if row.State != TurnRecoverable {
			return decline(TurnClaimNotReady, "")
		}
		var latest string
		if err := tx.QueryRow(ctx, `SELECT latest_owner_input FROM conversation_turn_controls
		 WHERE logical_machine=$1 AND logical_session=$2`, f.Machine, f.Session).Scan(&latest); err != nil {
			return err
		}
		if latest != f.ClientMsgID {
			return decline(TurnClaimNewInput, TurnCancelled)
		}
		if row.AutoResumeCount >= 1 {
			return decline(TurnClaimBudget, TurnNeedsManual)
		}
		if row.CheckpointRef != f.CheckpointRef || row.CheckpointSeq != f.CheckpointSeq || f.CheckpointRef == "" {
			result = &TurnResumeClaim{Turn: row, Reason: TurnClaimNoCheckpoint}
			return nil
		}
		var pending bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM conversation_inputs
		 WHERE logical_machine=$1 AND logical_session=$2 AND state IN ('queued','sending','in_doubt')
		   AND (position > $3 OR client_msg_id <> $4))`, f.Machine, f.Session, row.InputSeq, f.ClientMsgID).Scan(&pending); err != nil {
			return err
		}
		if pending {
			return decline(TurnClaimInputPending, TurnCancelled)
		}
		var approval bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(
		  SELECT 1 FROM interactions i
		  WHERE i.machine_id=$3 AND i.session_id=$4 AND i.status='pending') OR EXISTS(
		  SELECT 1 FROM conversation_interaction_routes r JOIN interactions i ON i.id=r.interaction_id
		  WHERE r.logical_machine=$1 AND r.logical_session=$2 AND r.pending AND i.status='pending')`,
			f.Machine, f.Session, f.SegmentMachine, f.SegmentSession).Scan(&approval); err != nil {
			return err
		}
		if approval {
			return decline(TurnClaimApproval, "")
		}
		expires := time.Now().Add(ttl)
		_, err = tx.Exec(ctx, `UPDATE conversation_turn_executions
		 SET state='resuming',auto_resume_count=auto_resume_count+1,attempt=attempt+1,
		     claim_token=$4,claim_expires_at=$5,updated_at=now(),reason=''
		 WHERE logical_machine=$1 AND logical_session=$2 AND client_msg_id=$3`,
			f.Machine, f.Session, f.ClientMsgID, token, expires)
		if err != nil {
			return err
		}
		row.State, row.AutoResumeCount, row.Attempt = TurnResuming, row.AutoResumeCount+1, row.Attempt+1
		row.ClaimToken, row.ClaimExpiresAt = token, &expires
		result = &TurnResumeClaim{Turn: row}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// TurnResumeDispatchCurrent re-checks the durable fence immediately before
// stdin/RPC dispatch without consuming the budget again.
func (d *DB) TurnResumeDispatchCurrent(ctx context.Context, f TurnResumeFence, token string) (bool, error) {
	var ok bool
	err := d.pool.QueryRow(ctx, `SELECT EXISTS(
	  SELECT 1 FROM conversation_turn_executions t
	  JOIN logical_conversations c ON c.machine_id=t.logical_machine AND c.session_id=t.logical_session
	  JOIN conversation_turn_controls k ON k.logical_machine=t.logical_machine AND k.logical_session=t.logical_session
	  WHERE t.logical_machine=$1 AND t.logical_session=$2 AND t.client_msg_id=$3
	    AND t.state='resuming' AND t.claim_token=$4 AND t.claim_expires_at > clock_timestamp()
	    AND c.epoch=$5 AND c.deleted_at IS NULL AND k.owner_generation=$6 AND k.stop_generation=$7
	    AND k.latest_owner_input=$3 AND t.segment_id=$8 AND t.checkpoint_ref=$9
	    AND NOT EXISTS(SELECT 1 FROM conversation_inputs i WHERE i.logical_machine=$1 AND i.logical_session=$2
	      AND i.state IN ('queued','sending','in_doubt') AND i.position > t.input_seq))`,
		f.Machine, f.Session, f.ClientMsgID, token, f.Epoch, f.OwnerGeneration, f.StopGeneration,
		f.SegmentID, f.CheckpointRef).Scan(&ok)
	return ok, err
}

// FinishTurnExecution settles only the matching claim. A late completion from
// an older generation cannot overwrite a cancelled or superseded turn.
func (d *DB) FinishTurnExecution(ctx context.Context, machine, session, input, token, state, reason string) (bool, error) {
	if state != TurnDone && state != TurnNeedsManual && state != TurnCancelled {
		return false, errors.New("invalid terminal turn state")
	}
	tag, err := d.pool.Exec(ctx, `UPDATE conversation_turn_executions
	 SET state=$5,reason=$6,claim_token='',claim_expires_at=NULL,finished_at=now(),updated_at=now()
	 WHERE logical_machine=$1 AND logical_session=$2 AND client_msg_id=$3
	   AND (($4<>'' AND state='resuming' AND claim_token=$4)
	        OR ($4='' AND state IN ('pending','running','recoverable')))`,
		machine, session, input, token, state, reason)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// TurnResumeCheckByToken re-reads all ownership fences from the claim token at
// the last possible moment before the node writes the continuation. It does
// not consume another attempt or extend the claim.
func (d *DB) TurnResumeCheckByToken(ctx context.Context, machine, session, input, token string) (bool, error) {
	var ok bool
	err := d.pool.QueryRow(ctx, `SELECT EXISTS(
	  SELECT 1 FROM conversation_turn_executions t
	  JOIN logical_conversations c ON c.machine_id=t.logical_machine AND c.session_id=t.logical_session
	  JOIN conversation_turn_controls k ON k.logical_machine=t.logical_machine AND k.logical_session=t.logical_session
	  WHERE t.logical_machine=$1 AND t.logical_session=$2 AND t.client_msg_id=$3
	    AND t.state='resuming' AND t.claim_token=$4 AND t.claim_expires_at > clock_timestamp()
	    AND c.epoch=t.epoch AND c.deleted_at IS NULL
	    AND k.owner_generation=t.owner_generation AND k.stop_generation=t.stop_generation
	    AND k.latest_owner_input=t.client_msg_id
	    AND NOT EXISTS(SELECT 1 FROM conversation_inputs i WHERE i.logical_machine=$1 AND i.logical_session=$2
	      AND i.state IN ('queued','sending','in_doubt') AND i.position > t.input_seq)
	    AND NOT EXISTS(SELECT 1 FROM interactions x WHERE x.machine_id=t.segment_machine AND x.session_id=t.segment_session AND x.status='pending')
	)`, machine, session, input, token).Scan(&ok)
	return ok, err
}
