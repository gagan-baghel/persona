package db

import (
	"context"
	"testing"
)

func TestLogicalConversationSweepGateAndSessionLookupEmptySchema(t *testing.T) {
	d, ctx := open(t), context.Background()
	needed, err := d.LogicalSweepNeeded(ctx)
	if err != nil || needed {
		t.Fatalf("empty schema sweep needed=%v err=%v", needed, err)
	}
	rows, err := d.LogicalConversationsForSession(ctx, "missing-session")
	if err != nil || len(rows) != 0 {
		t.Fatalf("missing session rows=%d err=%v", len(rows), err)
	}
}
