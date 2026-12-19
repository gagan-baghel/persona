package sysmon

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNvidiaReadingsKeepZeroAndExpireIndependently(t *testing.T) {
	collector := &nvidiaCollector{}
	start := time.Unix(1000, 0)
	collector.record("2,NVIDIA RTX 4090,[N/A],32,24564", start)
	collector.record(`0, "NVIDIA Device, v2", 0, 0, 8192`, start)
	collector.record("1,broken", start)
	collector.record("No devices were found", start)
	readings := collector.latest(start)
	if len(readings) != 2 || readings[0].Index != 0 || readings[1].Index != 2 {
		t.Fatalf("expected cards 0 and 2 in order, got %+v", readings)
	}
	card := readings[0]
	if card.Name != "NVIDIA Device, v2" || card.UtilizationPercent == nil || *card.UtilizationPercent != 0 ||
		card.MemoryUsedBytes == nil || *card.MemoryUsedBytes != 0 || card.MemoryTotalBytes == nil || *card.MemoryTotalBytes != 8<<30 {
		t.Fatalf("card 0 lost its name, zero values, or MiB-to-bytes conversion: %+v", card)
	}
	card = readings[1]
	if card.UtilizationPercent != nil || card.MemoryUsedBytes == nil || *card.MemoryUsedBytes != 32<<20 {
		t.Fatalf("card 2 lost its reported memory or used zero for missing utilization: %+v", card)
	}

	collector.record("2,NVIDIA RTX 4090,32,2,24564", start.Add(time.Second))
	readings = collector.latest(start.Add(nvidiaFresh))
	if len(readings) != 1 || readings[0].Index != 2 || readings[0].UtilizationPercent == nil || *readings[0].UtilizationPercent != 32 {
		t.Fatalf("fresh GPU should outlive stale card: %+v", readings)
	}
	collector.record("2,NVIDIA RTX 4090,NaN,-1,8796093022208", start.Add(nvidiaFresh))
	if got := collector.latest(start.Add(nvidiaFresh)); len(got) != 0 {
		t.Fatalf("an invalid replacement should clear the old reading: %+v", got)
	}
}

func TestNvidiaReadingsMalformedRowAndCommandExit(t *testing.T) {
	collector := &nvidiaCollector{}
	now := time.Unix(1000, 0)
	collector.record("0,NVIDIA A,20,1,8192", now)
	collector.record("1,NVIDIA B,24,2,8192", now)
	collector.record("-1,NVIDIA C,20,1,8192", now)
	collector.record("64,NVIDIA C,20,1,8192", now)
	collector.record("0,NVIDIA A,20", now)
	if got := collector.latest(now); len(got) != 1 || got[0].Index != 1 {
		t.Fatalf("the malformed row should clear only the matching card: %+v", got)
	}
	collector.clear()
	if got := collector.latest(now); len(got) != 0 {
		t.Fatalf("sampler exit should clear every old reading: %+v", got)
	}
}

func TestLinuxCollectorReadsNvidiaCommand(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if got := NewCollector(t.Context()); got.(*linuxCollector).gpus != nil {
		got.Close()
		t.Fatal("a missing nvidia-smi must not start a sampler")
	}
	command := filepath.Join(dir, "nvidia-smi")
	if err := os.WriteFile(command, []byte(`#!/bin/sh
[ "$1" = '--query-gpu=index,name,utilization.gpu,memory.used,memory.total' ] &&
[ "$2" = '--format=csv,noheader,nounits' ] && [ "$3" = '--loop=10' ] || exit 1
printf '%s\n' '1,NVIDIA B,25,1024,8192' '0,NVIDIA A,0,0,8192'
exec /bin/sleep 30
`), 0o700); err != nil {
		t.Fatal(err)
	}
	collector := NewCollector(t.Context())
	t.Cleanup(collector.Close)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case <-timeout:
			t.Fatal("collector did not report the fixture GPUs")
		case now := <-tick.C:
			sample := collector.Sample(now)
			if len(sample.GPUs) == 2 && sample.GPUs[0].Index == 0 && sample.GPUs[1].Index == 1 {
				return
			}
		}
	}
}
