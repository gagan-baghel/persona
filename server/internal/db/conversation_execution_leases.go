package db

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Execution leases (#18578) replace the callback that held a FOR SHARE transaction open across a node RPC or a
// person's approval. Every primitive here is one short transaction with no callback: it commits before it returns,
// so the connection is back in the pool before the caller does any I/O. The fence against a switch, an activation
// or an older manager is the live lease row and the triggers of migration 20261130180000, never an open transaction.

// ErrConversationLeaseLost: the lease is gone (released, expired and taken over, or its conversation deleted) or
// its conversation moved to another epoch. The holder must not settle or keep acting under it.
var ErrConversationLeaseLost = errors.New("conversation execution lease lost")

// ConversationLeaseKind names what a lease guards. The set is closed by the table's CHECK constraint.
type ConversationLeaseKind struct{ name string }

// String returns the lease kind's database value.
func (k ConversationLeaseKind) String() string { return k.name }

var (
	// LeaseSend: an owner's or a node's direct send to the active segment.
	LeaseSend = ConversationLeaseKind{"send"}
	// LeaseControl: a control call (modes, switch, resume, warm, watch...) on the active segment.
	LeaseControl = ConversationLeaseKind{"control"}
	// LeaseA2A: a background delivery that needs earlier owner input settled first.
	LeaseA2A = ConversationLeaseKind{"a2a"}
	// LeaseInputDrain: the delivery of one claimed queued input.
	LeaseInputDrain = ConversationLeaseKind{"input_drain"}
)

// ConversationLeaseRequest is what AcquireConversationLease checks and records.
type ConversationLeaseRequest struct {
	Machine, Session string
	// Epoch is the epoch the caller resolved its route at; a different current epoch is ErrConversationEpoch.
	Epoch int64
	Kind  ConversationLeaseKind
	// Holder names the manager process (a fresh id per start).
	Holder string
	// Purpose is a short label for operators (the RPC method).
	Purpose string
	// InputMsgID is the queued input an input_drain lease delivers.
	InputMsgID string
	// TTL bounds the lease: a holder that dies stops blocking switches after it.
	TTL time.Duration
	// RequireDrained refuses with ErrConversationSwitchBusy while a switch is unfinished or owner input is pending
	// (the drained check the removed callback API made).
	RequireDrained bool
}

// ConversationLease is a granted lease. ID and Token together are the compare-and-set key for renew and release.
type ConversationLease struct {
	ID, Token        string
	Machine, Session string
	Segment          string
	Epoch            int64
	Kind             ConversationLeaseKind
	InputMsgID       string
	ExpiresAt        time.Time
}

const (
	conversationLeaseMinTTL = time.Second
	conversationLeaseMaxTTL = 30 * time.Minute
)

func leaseRandom() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func clampLeaseTTL(ttl time.Duration) time.Duration {
	return min(max(ttl, conversationLeaseMinTTL), conversationLeaseMaxTTL)
}

// AcquireConversationLease checks, in one short transaction, that the conversation is not deleted and is still at
// req.Epoch (and drained when asked), records a lease for its active segment and commits. It returns the lease and
// the conversation as read under that check. A concurrent activation holds the row FOR UPDATE NOWAIT: this waits for
// it briefly and then sees the new epoch.
func (d *DB) AcquireConversationLease(ctx context.Context, req ConversationLeaseRequest) (*ConversationLease, *LogicalConversation, error) {
	if req.Machine == "" || req.Session == "" || req.Holder == "" || req.Epoch <= 0 {
		return nil, nil, errors.New("incomplete conversation lease request")
	}
	switch req.Kind {
	case LeaseSend, LeaseControl, LeaseA2A, LeaseInputDrain:
	default:
		return nil, nil, errors.New("invalid conversation lease kind")
	}
	if len(req.Purpose) > 128 {
		req.Purpose = req.Purpose[:128]
	}
	ttl := clampLeaseTTL(req.TTL)
	var lease *ConversationLease
	var conv *LogicalConversation
	err := conversationTransaction(ctx, d, func(ctx context.Context, tx pgx.Tx) error {
		c, err := checkConversationEpochTx(ctx, tx, req.Machine, req.Session, req.Epoch)
		if err != nil {
			return err
		}
		if req.RequireDrained {
			pending, err := conversationInputPending(ctx, tx, req.Machine, req.Session)
			if err != nil {
				return err
			}
			if c.Switch != nil || pending {
				return ErrConversationSwitchBusy
			}
		}
		active, ok := c.Active()
		if !ok {
			return ErrConversationEpoch
		}
		// Expired leases of this conversation are taken over here: they block nothing already (the triggers
		// ignore them), and removing them keeps the table to live holders.
		if _, err := tx.Exec(ctx, `DELETE FROM conversation_execution_leases WHERE logical_machine=$1 AND logical_session=$2 AND expires_at <= clock_timestamp()`, req.Machine, req.Session); err != nil {
			return err
		}
		l := &ConversationLease{ID: leaseRandom(), Token: leaseRandom(), Machine: req.Machine, Session: req.Session, Segment: active.ID, Epoch: req.Epoch, Kind: req.Kind, InputMsgID: req.InputMsgID}
		if err := tx.QueryRow(ctx, `INSERT INTO conversation_execution_leases(lease_id,lease_token,logical_machine,logical_session,segment_id,epoch,kind,purpose,holder_id,input_msg_id,acquired_at,expires_at)
		 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,clock_timestamp(),clock_timestamp()+make_interval(secs => $11))
		 RETURNING expires_at`, l.ID, l.Token, l.Machine, l.Session, l.Segment, l.Epoch, l.Kind.String(), req.Purpose, req.Holder, l.InputMsgID, ttl.Seconds()).Scan(&l.ExpiresAt); err != nil {
			return err
		}
		lease, conv = l, c
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return lease, conv, nil
}

// RenewConversationLease extends a live lease by ttl from now. It is a compare-and-set on the lease id, token and
// epoch: a lease that expired, was released, lost its conversation, or whose conversation moved to another epoch is
// ErrConversationLeaseLost and is not revived.
func (d *DB) RenewConversationLease(ctx context.Context, l *ConversationLease, ttl time.Duration) (time.Time, error) {
	if l == nil {
		return time.Time{}, ErrConversationLeaseLost
	}
	var until time.Time
	err := d.pool.QueryRow(ctx, `UPDATE conversation_execution_leases x SET expires_at=clock_timestamp()+make_interval(secs => $4)
	 FROM logical_conversations c
	 WHERE x.lease_id=$1 AND x.lease_token=$2 AND x.epoch=$3 AND x.expires_at > clock_timestamp()
	   AND c.machine_id=x.logical_machine AND c.session_id=x.logical_session AND c.epoch=x.epoch AND c.deleted_at IS NULL
	 RETURNING x.expires_at`, l.ID, l.Token, l.Epoch, clampLeaseTTL(ttl).Seconds()).Scan(&until)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, ErrConversationLeaseLost
	}
	if err != nil {
		return time.Time{}, err
	}
	l.ExpiresAt = until
	return until, nil
}

// ReleaseConversationLease removes the lease (compare-and-set on id and token). Releasing a lease that is already
// gone is not an error: deletion, expiry and an earlier release all end it the same way.
func (d *DB) ReleaseConversationLease(ctx context.Context, l *ConversationLease) error {
	if l == nil {
		return nil
	}
	_, err := d.pool.Exec(ctx, `DELETE FROM conversation_execution_leases WHERE lease_id=$1 AND lease_token=$2`, l.ID, l.Token)
	return err
}

// CheckConversationEpoch is the read-only form of the check: the conversation is not deleted and is at epoch. It
// takes no lease and holds nothing once it returns; callers use it to authenticate a call (a tool, a card, an answer)
// whose fence is elsewhere (the pending interaction row, or the lease of the send that carries it).
func (d *DB) CheckConversationEpoch(ctx context.Context, machine, session string, epoch int64) (*LogicalConversation, error) {
	var c *LogicalConversation
	err := conversationTransaction(ctx, d, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		c, err = checkConversationEpochTx(ctx, tx, machine, session, epoch)
		return err
	})
	return c, err
}

func checkConversationEpochTx(ctx context.Context, tx pgx.Tx, machine, session string, epoch int64) (*LogicalConversation, error) {
	var current int64
	var deleted bool
	err := tx.QueryRow(ctx, `SELECT epoch,deleted_at IS NOT NULL FROM logical_conversations WHERE machine_id=$1 AND session_id=$2 FOR SHARE`, machine, session).Scan(&current, &deleted)
	if err != nil {
		return nil, err
	}
	if deleted {
		return nil, ErrConversationDeleted
	}
	if current != epoch {
		return nil, ErrConversationEpoch
	}
	return readLogicalConversation(ctx, tx, machine, session)
}

// requireNoLiveExecutionLease refuses a switch-lifecycle step while a holder executes at the current epoch. The
// caller holds the conversation row FOR UPDATE, so no new lease can be granted until it commits.
func requireNoLiveExecutionLease(ctx context.Context, tx pgx.Tx, machine, session string) error {
	var live bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM conversation_execution_leases WHERE logical_machine=$1 AND logical_session=$2 AND expires_at > clock_timestamp())`, machine, session).Scan(&live); err != nil {
		return err
	}
	if live {
		return ErrConversationSwitchBusy
	}
	return nil
}

// requireNoInputDrainLease refuses to settle a queued input by hand or by deadline while a drain delivers it.
func requireNoInputDrainLease(ctx context.Context, tx pgx.Tx, machine, session, input string) error {
	var live bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM conversation_execution_leases WHERE logical_machine=$1 AND logical_session=$2 AND kind='input_drain' AND input_msg_id=$3 AND expires_at > clock_timestamp())`, machine, session, input).Scan(&live); err != nil {
		return err
	}
	if live {
		return ErrConversationSwitchBusy
	}
	return nil
}

// ManagerBackgroundLease is a named lease a background sweep holds on one manager at a time.
type ManagerBackgroundLease struct {
	Name, Holder, Token string
	ExpiresAt           time.Time
}

// AcquireManagerBackgroundLease grants name to holder when it is free or expired (or already held by holder, which
// renews it). nil, nil: another live holder has it.
func (d *DB) AcquireManagerBackgroundLease(ctx context.Context, name, holder string, ttl time.Duration) (*ManagerBackgroundLease, error) {
	if name == "" || holder == "" {
		return nil, errors.New("incomplete background lease request")
	}
	// Ownership heartbeats are tiny primary-key updates. Keep them off the saturated background pool so a long
	// sweep cannot make its own lease expire (and so lose ownership) while waiting for a connection.
	ctx = Control(ctx)
	l := &ManagerBackgroundLease{Name: name, Holder: holder, Token: leaseRandom()}
	err := d.pool.QueryRow(ctx, `INSERT INTO manager_background_leases(name,holder_id,lease_token,acquired_at,expires_at)
	 VALUES($1,$2,$3,clock_timestamp(),clock_timestamp()+make_interval(secs => $4))
	 ON CONFLICT(name) DO UPDATE SET holder_id=EXCLUDED.holder_id,lease_token=EXCLUDED.lease_token,acquired_at=EXCLUDED.acquired_at,expires_at=EXCLUDED.expires_at
	 WHERE manager_background_leases.expires_at <= clock_timestamp() OR manager_background_leases.holder_id=EXCLUDED.holder_id
	 RETURNING expires_at`, name, holder, l.Token, clampLeaseTTL(ttl).Seconds()).Scan(&l.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return l, nil
}

// RenewManagerBackgroundLease extends l between a sweep's checkpoints; ErrConversationLeaseLost once another holder
// took it over.
func (d *DB) RenewManagerBackgroundLease(ctx context.Context, l *ManagerBackgroundLease, ttl time.Duration) error {
	if l == nil {
		return ErrConversationLeaseLost
	}
	ctx = Control(ctx)
	err := d.pool.QueryRow(ctx, `UPDATE manager_background_leases SET expires_at=clock_timestamp()+make_interval(secs => $3)
	 WHERE name=$1 AND lease_token=$2 AND expires_at > clock_timestamp() RETURNING expires_at`, l.Name, l.Token, clampLeaseTTL(ttl).Seconds()).Scan(&l.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrConversationLeaseLost
	}
	return err
}

// ReleaseManagerBackgroundLease lets l go; a lease another holder took over is left alone.
func (d *DB) ReleaseManagerBackgroundLease(ctx context.Context, l *ManagerBackgroundLease) error {
	if l == nil {
		return nil
	}
	ctx = Control(ctx)
	_, err := d.pool.Exec(ctx, `DELETE FROM manager_background_leases WHERE name=$1 AND lease_token=$2`, l.Name, l.Token)
	return err
}
