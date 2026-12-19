package assistantwire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestHealthDBPingFailureNamesTimeouts(t *testing.T) {
	if got := HealthDBPingFailure(fmt.Errorf("select 1: %w", context.DeadlineExceeded)); got != HealthDBTimeout {
		t.Fatalf("a ping past its deadline is %q, want %q", got, HealthDBTimeout)
	}
	if got := HealthDBPingFailure(errors.New("connection refused")); got != HealthDBUnreachable {
		t.Fatalf("a refused ping is %q, want %q", got, HealthDBUnreachable)
	}
	for _, f := range []HealthDBFailure{HealthDBUnreachable, HealthDBTimeout, HealthDBUnexpectedPing} {
		if !f.Valid() {
			t.Fatalf("%q is not valid", f)
		}
	}
	for _, r := range []PoolRole{PoolRoleSingle, PoolRoleForeground, PoolRoleBackground, PoolRoleControl} {
		if !r.Valid() {
			t.Fatalf("pool role %q is not valid", r)
		}
	}
	if HealthDBFailure("connection refused").Valid() || PoolRole("primary").Valid() {
		t.Fatal("an unknown value passed Valid")
	}
}

// A hub and a manager of different versions read each other's report during a rolling upgrade: db_error stays a
// string and the pool roles keep their words.
func TestHealthDeepReportReadsAcrossVersions(t *testing.T) {
	var old HealthDeepReport
	if err := json.Unmarshal([]byte(`{"ok":false,"db_reachable":false,"db_error":"dial tcp: connection refused",`+
		`"pools":[{"role":"fg","max_conns":4},{"role":""}]}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.DBError.Valid() || old.DBError != "dial tcp: connection refused" {
		t.Fatalf("an older manager's free-text db_error came back as %q", old.DBError)
	}
	if len(old.Pools) != 2 || old.Pools[0].Role != PoolRoleForeground || old.Pools[1].Role != PoolRoleSingle {
		t.Fatalf("pool roles: %+v", old.Pools)
	}
	if old.DBLockWaiting != 0 || old.DBLockNotAvailableTotal != 0 || len(old.DBLockWaitRows) != 0 {
		t.Fatalf("an old report invented lock telemetry: %+v", old)
	}
	raw, err := json.Marshal(HealthDeepReport{DBError: HealthDBTimeout, DBErrorMessage: "context deadline exceeded",
		Pools: []PoolStatView{{Role: PoolRoleControl}}, DBLockWaiting: 1, DBLockNotAvailableTotal: 2,
		DBLockWaitRows: []LockWaitView{{PID: 42, WaitEvent: "transactionid"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"db_error":"timeout"`, `"db_error_message":"context deadline exceeded"`, `"role":"ctl"`,
		`"db_lock_waiting":1`, `"db_lock_not_available_total":2`, `"wait_event":"transactionid"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("report JSON lacks %s: %s", want, raw)
		}
	}
	var asOld struct {
		DBError string `json:"db_error"`
		Pools   []struct {
			Role string `json:"role"`
		} `json:"pools"`
	}
	if err := json.Unmarshal(raw, &asOld); err != nil || asOld.DBError != "timeout" || asOld.Pools[0].Role != "ctl" {
		t.Fatalf("an older hub cannot read the report: %v %+v", err, asOld)
	}
}
