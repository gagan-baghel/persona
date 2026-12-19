package nodeproto

// ParkWatch promises bounded watch.check execution with a full output digest,
// literal-match evaluation and a bounded untrusted summary. Older nodes are never
// asked to run a watch through routine.check.
const ParkWatch = "park_watch_v1"

// ParkWatchPatterns adds explicit any-of literal and RE2 matching to watch.check.
const ParkWatchPatterns = "park_watch_patterns_v1"

// ParkWatchSinkRedirects supports safe sink redirections on POSIX nodes.
const ParkWatchSinkRedirects = "park_watch_sink_redirects_v1"

func init() { Announced = append(Announced, ParkWatch, ParkWatchPatterns, ParkWatchSinkRedirects) }
