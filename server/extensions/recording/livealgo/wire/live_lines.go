package wire

// LiveLine is one position of the live log as GET .../live?from= gives it
// ("" text included: a placeholder position). N is the position's index in
// the full log; Source is whose text it is ("hub" or "device") and stays a
// plain string exactly as Segment.Source does (absent in device mode).
type LiveLine struct {
	N      int
	Start  float64
	End    float64
	Text   string
	Source string
}
