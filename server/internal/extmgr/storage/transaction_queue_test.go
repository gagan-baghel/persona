package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestAtomicQueueAndProgressTransactionRollsBackTogether(t *testing.T) {
	state, scope, now := NewState(), testScope(), time.Now()
	in := Transaction{RequestID: NewRequestID(now), Operations: []Operation{
		{Kind: "put", Key: "state/progress", Data: encoded("queued")},
		{Kind: "enqueue", Key: "queue/jobs", Dedup: "fixture", Data: encoded("work")},
	}}
	if _, changed, err := call(t, &state, scope, "storage.transaction", in, now); err != nil || !changed {
		t.Fatal(err)
	}
	if len(state.Queues["queue/jobs"]) != 1 || state.Entries["state/progress"].Data != encoded("queued") {
		t.Fatal("progress and queue were not committed together")
	}
	before := jsonValue(t, state)
	bad := Transaction{RequestID: NewRequestID(now), Operations: []Operation{
		{Kind: "put", Key: "state/progress", Data: encoded("must rollback")},
		{Kind: "enqueue", Key: "queue/jobs", Dedup: "fixture", Data: encoded("changed work")},
	}}
	if _, _, err := call(t, &state, scope, "storage.transaction", bad, now); !errors.Is(err, ErrConflict) || before != jsonValue(t, state) {
		t.Fatal("queue conflict partially committed progress", err)
	}
	var id string
	for key := range state.Queues["queue/jobs"] {
		id = key
	}
	if _, _, err := call(t, &state, scope, "storage.queue.claim", Claim{RequestID: NewRequestID(now), Key: "queue/jobs", LeaseSeconds: 30}, now); err != nil {
		t.Fatal(err)
	}
	lease := state.Queues["queue/jobs"][id].Lease
	ack := Transaction{RequestID: NewRequestID(now), Operations: []Operation{
		{Kind: "put", Key: "state/progress", Data: encoded("completed")},
		{Kind: "ack", Key: "queue/jobs", JobID: id, Lease: lease},
	}}
	first, _, err := call(t, &state, scope, "storage.transaction", ack, now)
	if err != nil {
		t.Fatal(err)
	}
	if state.Entries["state/progress"].Data != encoded("completed") || state.Queues["queue/jobs"][id].State != "completed" {
		t.Fatal("completion and queue receipt not atomic")
	}
	replayed, changed, err := call(t, &state, scope, "storage.transaction", ack, now)
	if err != nil || changed || jsonValue(t, first) != jsonValue(t, replayed) {
		t.Fatal("completion replay changed result", err)
	}
}

func TestDeletedBlobMutationReplayAndCurrentGrantAreBothEnforced(t *testing.T) {
	state, scope, now := NewState(), testScope(), time.Now()
	value, _, err := call(t, &state, scope, "storage.blob.create", CreateBlob{RequestID: NewRequestID(now), Key: "media/fixture"}, now)
	if err != nil {
		t.Fatal(err)
	}
	handle := value.(map[string]string)["handle"]
	in := MutateBlob{RequestID: NewRequestID(now), Key: "media/fixture", Handle: handle}
	first, _, err := call(t, &state, scope, "storage.blob.delete", in, now)
	if err != nil {
		t.Fatal(err)
	}
	value, changed, err := call(t, &state, scope, "storage.blob.delete", in, now)
	if err != nil || changed || jsonValue(t, first) != jsonValue(t, value) {
		t.Fatal("lost delete response could not replay", err)
	}
	scope.Granted.Keys = []string{"state/only"}
	scope.Granted.Patterns = nil
	if _, _, err := call(t, &state, scope, "storage.blob.delete", in, now); !errors.Is(err, ErrDenied) {
		t.Fatal("receipt bypassed grant withdrawal", err)
	}
}

func TestGrantFlagsAndAggregateBytesDoNotAdmitPrivilegeOrTruncation(t *testing.T) {
	state, scope, now := NewState(), testScope(), time.Now()
	scope.Granted.Queues = false
	queue := Transaction{RequestID: NewRequestID(now), Operations: []Operation{{Kind: "enqueue", Key: "queue/jobs", Dedup: "one", Data: encoded("payload")}}}
	if _, _, err := call(t, &state, scope, "storage.transaction", queue, now); !errors.Is(err, ErrDenied) {
		t.Fatal("transaction bypassed separate queue flag", err)
	}
	scope.Granted.Blobs = false
	if _, _, err := call(t, &state, scope, "storage.blob.create", CreateBlob{RequestID: NewRequestID(now), Key: "media/one"}, now); !errors.Is(err, ErrDenied) {
		t.Fatal("declared key bypassed separate blob flag", err)
	}
	// Build a valid logical-key aggregate directly; the last value crosses the
	// decoded-byte cap without allocating or increasing an RPC frame.
	state = NewState()
	payload := encoded(string(make([]byte, ValueMost)))
	for i := 0; i < 128; i++ {
		state.Entries["state/"+time.Unix(int64(i), 0).UTC().Format("150405")] = Entry{Revision: "fixture", Data: payload}
	}
	if err := state.Validate(); !errors.Is(err, ErrQuota) {
		t.Fatal("aggregate value quota was not enforced", err)
	}
	invalid := json.RawMessage(`{"key":"state/one"}{"key":"state/two"}`)
	state = NewState()
	if _, _, err := Execute(&state, scope, "storage.get", invalid, now); !errors.Is(err, ErrInvalid) {
		t.Fatal("concatenated request accepted", err)
	}
}

func TestTransactionReceiptCannotBypassWithdrawnQueueFlag(t *testing.T) {
	state, scope, now := NewState(), testScope(), time.Now()
	in := Transaction{RequestID: NewRequestID(now), Operations: []Operation{{Kind: "enqueue", Key: "queue/jobs", Dedup: "fixture", Data: encoded("work")}}}
	if _, _, err := call(t, &state, scope, "storage.transaction", in, now); err != nil {
		t.Fatal(err)
	}
	before := jsonValue(t, state)
	scope.Granted.Queues = false
	if _, changed, err := call(t, &state, scope, "storage.transaction", in, now); !errors.Is(err, ErrDenied) || changed || jsonValue(t, state) != before {
		t.Fatal("live receipt bypassed withdrawn queue authority", err)
	}
}

func TestClaimReceiptDoesNotReviveExpiredOrReplacedLease(t *testing.T) {
	for _, scenario := range []string{"expired", "replaced", "retry"} {
		t.Run(scenario, func(t *testing.T) {
			state, scope, now := NewState(), testScope(), time.Now()
			if _, _, err := call(t, &state, scope, "storage.queue.enqueue", Enqueue{RequestID: NewRequestID(now), Key: "queue/jobs", Dedup: "fixture", Data: encoded("work")}, now); err != nil {
				t.Fatal(err)
			}
			claim := Claim{RequestID: NewRequestID(now), Key: "queue/jobs", LeaseSeconds: 30}
			first, _, err := call(t, &state, scope, "storage.queue.claim", claim, now)
			if err != nil {
				t.Fatal(err)
			}
			if replay, changed, err := call(t, &state, scope, "storage.queue.claim", claim, now.Add(time.Second)); err != nil || changed || jsonValue(t, first) != jsonValue(t, replay) {
				t.Fatal("active claim could not recover its lost reply", err)
			}
			later := now.Add(2 * time.Second)
			switch scenario {
			case "expired":
				later = now.Add(31 * time.Second)
			case "replaced":
				scope.Run = "next-runtime"
				state.ReplaceRun(scope.Run)
			case "retry":
				for _, job := range state.Queues[claim.Key] {
					if _, _, err := call(t, &state, scope, "storage.queue.retry", Retry{RequestID: NewRequestID(now), Key: claim.Key, ID: job.ID, Lease: job.Lease, NotBefore: later.UnixMilli()}, now); err != nil {
						t.Fatal(err)
					}
				}
			}
			before := jsonValue(t, state)
			if _, changed, err := call(t, &state, scope, "storage.queue.claim", claim, later); !errors.Is(err, ErrStale) || changed || before != jsonValue(t, state) {
				t.Fatal("old claim receipt revived a lease", err)
			}
		})
	}
}

func TestCanonicalDataAndBoundedQueueNames(t *testing.T) {
	for _, value := range []string{"Zg==\n", "Zh==", "Zg==\r\n", "Zg"} {
		if _, err := decodeData(value, ValueMost); !errors.Is(err, ErrInvalid) {
			t.Fatalf("noncanonical base64 admitted: %q: %v", value, err)
		}
	}
	if data, err := decodeData("Zg==", ValueMost); err != nil || string(data) != "f" {
		t.Fatal("canonical base64 refused", err)
	}
	state := NewState()
	for i := 0; i <= EntriesMost; i++ {
		state.Queues["queue/"+time.Unix(int64(i), 0).UTC().Format("150405")] = map[string]*Job{}
	}
	if err := state.Validate(); !errors.Is(err, ErrQuota) {
		t.Fatal("empty queue names escaped the count quota", err)
	}
}

func TestQueueForgetRemovesEmptyQueueKeySoQuotaDoesNotLeak(t *testing.T) {
	state, scope := NewState(), testScope()
	now := time.Date(2026, 11, 21, 1, 0, 0, 0, time.UTC)

	for i := 0; i <= EntriesMost+1; i++ {
		now = now.Add(ReceiptLifetime + time.Second)
		key := fmt.Sprintf("queue/run-%03d", i)
		enq, _, err := call(t, &state, scope, "storage.queue.enqueue", Enqueue{
			RequestID: NewRequestID(now), Key: key, Dedup: "job", Data: encoded("work"),
		}, now)
		if err != nil {
			t.Fatalf("queue %d (%s) enqueue failed: %v", i, key, err)
		}
		id := enq.(map[string]string)["id"]
		if _, _, err := call(t, &state, scope, "storage.queue.claim", Claim{
			RequestID: NewRequestID(now), Key: key, LeaseSeconds: 30,
		}, now); err != nil {
			t.Fatalf("queue %d claim: %v", i, err)
		}
		lease := state.Queues[key][id].Lease
		if _, _, err := call(t, &state, scope, "storage.queue.ack", Settle{
			RequestID: NewRequestID(now), Key: key, ID: id, Lease: lease,
		}, now); err != nil {
			t.Fatalf("queue %d ack: %v", i, err)
		}
		if _, _, err := call(t, &state, scope, "storage.queue.forget", Settle{
			RequestID: NewRequestID(now), Key: key, ID: id,
		}, now); err != nil {
			t.Fatalf("queue %d forget: %v", i, err)
		}
		if _, exists := state.Queues[key]; exists {
			t.Fatalf("queue %d (%s) left an empty map in state.Queues after forgetting its last job", i, key)
		}
	}
	if len(state.Queues) != 0 {
		t.Fatalf("state.Queues still has %d entries after forgetting all jobs", len(state.Queues))
	}
}

func TestQueueAckClearsStaleLeaseFieldsInStateAndList(t *testing.T) {
	for _, viaTx := range []bool{false, true} {
		name := "queue_ack"
		if viaTx {
			name = "transaction_ack"
		}
		t.Run(name, func(t *testing.T) {
			state, scope := NewState(), testScope()
			now := time.Date(2026, 11, 21, 1, 0, 0, 0, time.UTC)
			key := "queue/jobs"
			enq, _, err := call(t, &state, scope, "storage.queue.enqueue", Enqueue{
				RequestID: NewRequestID(now), Key: key, Dedup: "job", Data: encoded("work"),
			}, now)
			if err != nil {
				t.Fatal(err)
			}
			id := enq.(map[string]string)["id"]
			if _, _, err := call(t, &state, scope, "storage.queue.claim", Claim{
				RequestID: NewRequestID(now), Key: key, LeaseSeconds: 30,
			}, now); err != nil {
				t.Fatal(err)
			}
			lease := state.Queues[key][id].Lease

			if viaTx {
				tx := Transaction{
					RequestID:  NewRequestID(now),
					Operations: []Operation{{Kind: "ack", Key: key, JobID: id, Lease: lease}},
				}
				if _, _, err := call(t, &state, scope, "storage.transaction", tx, now); err != nil {
					t.Fatal(err)
				}
			} else {
				ack := Settle{RequestID: NewRequestID(now), Key: key, ID: id, Lease: lease}
				if _, _, err := call(t, &state, scope, "storage.queue.ack", ack, now); err != nil {
					t.Fatal(err)
				}
			}

			job := state.Queues[key][id]
			if job.State != "completed" || job.Lease != "" || job.Run != "" || job.LeaseUntil != 0 {
				t.Fatalf("completed job retained stale lease metadata: %+v", job)
			}
			listed, _, err := call(t, &state, scope, "storage.queue.list", QueueList{Key: key}, now)
			if err != nil {
				t.Fatal(err)
			}
			items := listed.(map[string]any)["items"].([]JobView)
			if len(items) != 1 || items[0].State != "completed" || items[0].Lease != "" || items[0].LeaseUntil != 0 {
				t.Fatalf("storage.queue.list exposed stale lease metadata on completed job: %+v", items)
			}
		})
	}
}

func TestTransactionQueueRevisionReturnsErrInvalid(t *testing.T) {
	state, scope := NewState(), testScope()
	now := time.Date(2026, 11, 21, 1, 0, 0, 0, time.UTC)
	key := "queue/jobs"

	enq, _, err := call(t, &state, scope, "storage.queue.enqueue", Enqueue{
		RequestID: NewRequestID(now), Key: key, Dedup: "seed", Data: encoded("work"),
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	id := enq.(map[string]string)["id"]
	if _, _, err := call(t, &state, scope, "storage.queue.claim", Claim{
		RequestID: NewRequestID(now), Key: key, LeaseSeconds: 30,
	}, now); err != nil {
		t.Fatal(err)
	}
	lease := state.Queues[key][id].Lease
	rev := "unexpected-rev"
	before := jsonValue(t, state)

	enqTx := Transaction{
		RequestID:  NewRequestID(now),
		Operations: []Operation{{Kind: "enqueue", Key: key, Dedup: "new", Data: encoded("x"), Revision: &rev}},
	}
	if _, changed, err := call(t, &state, scope, "storage.transaction", enqTx, now); !errors.Is(err, ErrInvalid) || changed || jsonValue(t, state) != before {
		t.Fatalf("transaction enqueue with revision returned err=%v changed=%v, want ErrInvalid", err, changed)
	}

	ackTx := Transaction{
		RequestID:  NewRequestID(now),
		Operations: []Operation{{Kind: "ack", Key: key, JobID: id, Lease: lease, Revision: &rev}},
	}
	if _, changed, err := call(t, &state, scope, "storage.transaction", ackTx, now); !errors.Is(err, ErrInvalid) || changed || jsonValue(t, state) != before {
		t.Fatalf("transaction ack with revision returned err=%v changed=%v, want ErrInvalid", err, changed)
	}

	// Without queue grant, permission denial still takes precedence.
	noQueues := scope
	granted := *scope.Granted
	granted.Queues = false
	noQueues.Granted = &granted
	if _, _, err := call(t, &state, noQueues, "storage.transaction", enqTx, now); !errors.Is(err, ErrDenied) {
		t.Fatalf("transaction enqueue without queue grant returned %v, want ErrDenied", err)
	}
}
