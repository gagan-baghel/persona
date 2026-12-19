package hub

// The shared HTTP benchmark needs only the discard writer on Windows. Its
// byte-counting variant is defined alongside the Unix session benchmarks.
type discardResponse = discardWriter
