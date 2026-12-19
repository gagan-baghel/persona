package db

import (
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestOutsideActionAtomicConsumption(t *testing.T) {
	database := open(t)
	ctx := t.Context()
	at := time.Now().UTC().Truncate(time.Microsecond)
	target := TodoRow{ID: "todo_sample", Title: "Example", CreatedAt: at, UpdatedAt: at}
	if err := database.CreateTodo(ctx, target); err != nil {
		t.Fatal(err)
	}
	receipt := assistantwire.ActionReceipt{Status: "pending", ExpectedVersion: at.UnixMicro(), CreatedAt: at}
	write := OutsideActionWrite{ID: "decision", Caller: "sample", Key: "key", Create: true, Receipt: &receipt}
	if _, err := database.SaveOutsideAction(ctx, write, struct{}{}, &receipt); err != nil {
		t.Fatal(err)
	}
	write.Create, write.Target, write.Priority = false, target.ID, PriorityLow
	receipt.FinishedAt = time.Now()
	if _, err := database.SaveOutsideAction(ctx, write, make(chan int), &receipt); err == nil {
		t.Fatal("failed encoding must roll back")
	}
	current, err := database.GetTodo(ctx, target.ID)
	if err != nil || current.Priority != "" {
		t.Fatal(current, err)
	}
	results := make(chan error, 8)
	for range cap(results) {
		go func(request OutsideActionWrite, copyReceipt assistantwire.ActionReceipt) {
			request.Receipt = &copyReceipt
			_, err := database.SaveOutsideAction(ctx, request, struct{}{}, &copyReceipt)
			results <- err
		}(write, receipt)
	}
	won := 0
	for range cap(results) {
		if err := <-results; err == nil {
			won++
		} else if !errors.Is(err, ErrActionConsumed) {
			t.Fatal(err)
		}
	}
	current, err = database.GetTodo(ctx, target.ID)
	if err != nil || won != 1 || current.Priority != PriorityLow {
		t.Fatal(won, current, err)
	}
}
