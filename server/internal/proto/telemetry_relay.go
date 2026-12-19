package proto

// The spans a node relays through its manager (docs/protocol/protocol.md "Spans a node relays"): a node seldom has an
// OTLP Collector of its own, or a way to the operator's, so the manager asks a node that announces
// nodeproto.TelemetryRelay for them with MethodTelemetrySpans and exports them itself. A node only continues traces its
// manager handed it (a send's message.node): every span has a parent.

// MethodTelemetrySpans is the manager's call for the spans a node kept for it; the answer is RelaySpans.
const MethodTelemetrySpans = "telemetry.spans"

// RelaySpansMost and RelaySpansBytes bound one answer: its spans, and the bytes of its JSON.
const (
	RelaySpansMost  = 64
	RelaySpansBytes = 32 << 10
)

// RelayTraceID is a W3C trace id: 32 lowercase hex characters, not all zero.
type RelayTraceID string

// Valid says whether id has that shape.
func (id RelayTraceID) Valid() bool { return lowerHexID(string(id), 32) }

// RelaySpanID is a W3C span id: 16 lowercase hex characters, not all zero.
type RelaySpanID string

// Valid says whether id has that shape.
func (id RelaySpanID) Valid() bool { return lowerHexID(string(id), 16) }

// lowerHexID says whether s is n lowercase hex characters, not all of them zero.
func lowerHexID(s string, n int) bool {
	if len(s) != n {
		return false
	}
	nonZero := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
		nonZero = nonZero || c != '0'
	}
	return nonZero
}

// RelaySpanKind is a span's kind, as OpenTelemetry names them.
type RelaySpanKind string

const (
	RelaySpanInternal RelaySpanKind = "internal"
	RelaySpanServer   RelaySpanKind = "server"
	RelaySpanClient   RelaySpanKind = "client"
	RelaySpanProducer RelaySpanKind = "producer"
	RelaySpanConsumer RelaySpanKind = "consumer"
)

// Valid says whether k is one of the kinds above.
func (k RelaySpanKind) Valid() bool {
	switch k {
	case RelaySpanInternal, RelaySpanServer, RelaySpanClient, RelaySpanProducer, RelaySpanConsumer:
		return true
	}
	return false
}

// RelaySpanStatus is how a span ended.
type RelaySpanStatus string

const (
	RelayStatusOK    RelaySpanStatus = "ok"
	RelayStatusError RelaySpanStatus = "error"
	RelayStatusUnset RelaySpanStatus = "unset"
)

// Valid says whether s is one of the statuses above.
func (s RelaySpanStatus) Valid() bool {
	return s == RelayStatusOK || s == RelayStatusError || s == RelayStatusUnset
}

// RelaySpan is one span a node relays: already through the node's telemetry egress, so its name and attribute keys
// are on the allowlist and each value fits its key's kind. Start and End are Unix nanoseconds. Attributes come in three
// maps by the type of their value; a key is in at most one of them, and a string is 64 characters at most.
type RelaySpan struct {
	TraceID  RelayTraceID      `json:"trace_id"`
	SpanID   RelaySpanID       `json:"span_id"`
	ParentID RelaySpanID       `json:"parent_id"`
	Name     string            `json:"name"`
	Kind     RelaySpanKind     `json:"kind"`
	Start    int64             `json:"start"`
	End      int64             `json:"end"`
	Status   RelaySpanStatus   `json:"status"`
	Ints     map[string]int64  `json:"ints,omitempty"`
	Strings  map[string]string `json:"strings,omitempty"`
	Bools    map[string]bool   `json:"bools,omitempty"`
}

// RelaySpans is a node's answer to MethodTelemetrySpans: at most RelaySpansMost spans in at most RelaySpansBytes of
// JSON, and how many it dropped since the call before (its queue full, or more than its share of a minute).
type RelaySpans struct {
	Spans   []RelaySpan `json:"spans"`
	Dropped int         `json:"dropped"`
}
