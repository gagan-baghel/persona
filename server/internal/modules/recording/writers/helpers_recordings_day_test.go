package writers

import "time"

// dayClock is the day recordings' tests' day: 2026-11-11, recorded from 08:00 in the golden zone (Asia/Shanghai).
var dayClock = time.Date(2026, 11, 11, 8, 0, 0, 0, goldenZone)
