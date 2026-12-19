package memorydream

import (
	"fmt"
	"testing"
	"time"
)

// The style pass's watermark map evicts the expired entries before any active in-window entity.
func TestMemoryDreamStyleWatermarkEvictionKeepsActiveEntities(t *testing.T) {
	var p StyleProgress
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	cutoff := base.AddDate(0, 0, -memoryDreamStyleLookbackDays)
	const oldestScannedID int64 = 500
	for i := range 600 {
		if i < 300 {
			SetStyleWatermark(&p, fmt.Sprintf("chats:exp_id_%04d", i), int64(i+1), base.Add(24*time.Hour+time.Duration(i)*time.Minute), oldestScannedID, cutoff)
		} else {
			SetStyleWatermark(&p, fmt.Sprintf("chats:exp_age_%04d", i), oldestScannedID+int64(i), cutoff.Add(-time.Hour-time.Duration(i)*time.Minute), oldestScannedID, cutoff)
		}
	}
	for i := range 666 {
		SetStyleWatermark(&p, fmt.Sprintf("chats:active_%04d", i), oldestScannedID+1000+int64(i), base.Add(time.Duration(i)*time.Minute), oldestScannedID, cutoff)
	}
	if len(p.Entities) != StyleMaxWatermarks {
		t.Fatalf("watermark map len = %d, want %d", len(p.Entities), StyleMaxWatermarks)
	}
	for i := range 666 {
		if _, ok := p.Entities[fmt.Sprintf("chats:active_%04d", i)]; !ok {
			t.Fatalf("active in-window entity chats:active_%04d prematurely evicted", i)
		}
	}
}
