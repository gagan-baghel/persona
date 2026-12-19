package sysmon

import (
	"context"
	"encoding/csv"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/proto"
)

const (
	maxNvidiaGPUs = 64
	nvidiaFresh   = 3 * proto.MetricEvery
)

type nvidiaReading struct {
	at     time.Time
	metric proto.GPUMetric
}

// nvidiaCollector keeps one independently expiring reading per GPU index. The command prints one row per card and
// may print diagnostic lines while waiting for the next interval.
type nvidiaCollector struct {
	cancel context.CancelFunc
	mu     sync.Mutex
	cards  [maxNvidiaGPUs]nvidiaReading
}

func newNvidiaCollector(ctx context.Context, command string) *nvidiaCollector {
	ctx, cancel := context.WithCancel(ctx)
	c := &nvidiaCollector{cancel: cancel}
	every := strconv.Itoa(int(proto.MetricEvery / time.Second))
	go follow(ctx, time.Minute, nil, func(line string) { c.record(line, time.Now()) }, c.clear, command,
		"--query-gpu=index,name,utilization.gpu,memory.used,memory.total", "--format=csv,noheader,nounits", "--loop="+every)
	return c
}

func (c *nvidiaCollector) record(line string, at time.Time) {
	metric, ok := parseNvidiaReading(line)
	if metric.Index < 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if ok {
		c.cards[metric.Index] = nvidiaReading{at: at, metric: metric}
	} else {
		c.cards[metric.Index] = nvidiaReading{}
	}
}

func (c *nvidiaCollector) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.cards[:])
}

func (c *nvidiaCollector) latest(now time.Time) []proto.GPUMetric {
	c.mu.Lock()
	defer c.mu.Unlock()
	var readings []proto.GPUMetric
	for _, card := range c.cards {
		if !card.at.IsZero() && now.Sub(card.at) < nvidiaFresh {
			readings = append(readings, card.metric)
		}
	}
	return readings
}

// A malformed row for a known card clears its cached reading. Rows without a usable index may be diagnostics.
func parseNvidiaReading(line string) (proto.GPUMetric, bool) {
	r := csv.NewReader(strings.NewReader(line))
	r.FieldsPerRecord = 5
	r.TrimLeadingSpace = true
	fields, err := r.Read()
	if len(fields) == 0 {
		return proto.GPUMetric{Index: -1}, false
	}
	index, indexErr := strconv.Atoi(strings.TrimSpace(fields[0]))
	if indexErr != nil || index < 0 || index >= maxNvidiaGPUs {
		return proto.GPUMetric{Index: -1}, false
	}
	metric := proto.GPUMetric{Index: index}
	if err != nil {
		return metric, false
	}
	name := strings.TrimSpace(fields[1])
	if name == "" || len(name) > 160 || !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return metric, false
	}
	metric.Name = name
	if utilization, err := strconv.ParseFloat(strings.TrimSpace(fields[2]), 64); err == nil && utilization >= 0 && utilization <= 100 {
		metric.UtilizationPercent = &utilization
	}
	metric.MemoryUsedBytes = nvidiaMemoryBytes(fields[3])
	metric.MemoryTotalBytes = nvidiaMemoryBytes(fields[4])
	return metric, metric.UtilizationPercent != nil || metric.MemoryUsedBytes != nil || metric.MemoryTotalBytes != nil
}

func nvidiaMemoryBytes(field string) *int64 {
	const mib = 1 << 20
	value, err := strconv.ParseInt(strings.TrimSpace(field), 10, 64)
	if err != nil || value < 0 || value > math.MaxInt64/mib {
		return nil
	}
	bytes := value * mib
	return &bytes
}
