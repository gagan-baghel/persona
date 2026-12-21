package spendcap

import (
	"math"

	"github.com/nwverse/persona/server/internal/proto"
)

// EstimateCostUSD estimates the USD cost of token counts using price (USD per
// 1,000,000 tokens). Returns 0 when price is nil or contains non-finite values.
// cacheWrite1h is the subset of cacheWrite written to 1-hour cache; when greater
// than cacheWrite it is clamped to cacheWrite.
func EstimateCostUSD(price *proto.ModelPrice, input, output, cacheRead, cacheWrite, cacheWrite1h int64) float64 {
	if price == nil {
		return 0
	}
	inTok := max(input, 0)
	outTok := max(output, 0)
	crTok := max(cacheRead, 0)
	cwTok := max(cacheWrite, 0)
	cw1h := min(max(cacheWrite1h, 0), cwTok)
	cw5m := cwTok - cw1h

	rate := func(v float64) float64 {
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			return 0
		}
		return v
	}
	optRate := func(p *float64) float64 {
		if p == nil {
			return 0
		}
		return rate(*p)
	}

	inRate := rate(price.Input)
	outRate := rate(price.Output)
	crRate := optRate(price.CacheRead)
	cw5mRate := optRate(price.CacheWrite)
	cw1hRate := optRate(price.CacheWrite1h)
	if cw1hRate == 0 {
		cw1hRate = cw5mRate
	}

	cost := (float64(inTok)*inRate +
		float64(outTok)*outRate +
		float64(crTok)*crRate +
		float64(cw5m)*cw5mRate +
		float64(cw1h)*cw1hRate) / 1_000_000
	if math.IsNaN(cost) || math.IsInf(cost, 0) || cost < 0 {
		return 0
	}
	return cost
}
