package cachemonitor

import (
	"math"
	"strconv"
	"strings"
)

var tokenUnits = [...]struct {
	size float64
	name string
}{{1e3, "K"}, {1e6, "M"}, {1e9, "B"}, {1e12, "T"}}

func tokenCount(n int64) string {
	sign := ""
	if n < 0 {
		sign = "-"
	}
	v := math.Abs(float64(n))
	if v < 1000 {
		return sign + strconv.FormatFloat(v, 'f', 0, 64)
	}
	i := 0
	for i+1 < len(tokenUnits) && v >= tokenUnits[i+1].size {
		i++
	}
	for {
		x := v / tokenUnits[i].size
		digits := 2
		if x >= 100 {
			digits = 0
		} else if x >= 10 {
			digits = 1
		}
		scale := math.Pow(10, float64(digits))
		rounded := math.Round(x*scale) / scale
		if rounded >= 1000 && i+1 < len(tokenUnits) {
			i++
			continue
		}
		s := strconv.FormatFloat(rounded, 'f', digits, 64)
		if strings.Contains(s, ".") {
			s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		}
		return sign + s + tokenUnits[i].name
	}
}
