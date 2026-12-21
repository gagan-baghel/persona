package modelretry

import "testing"

func TestUpstreamStreamCutoffClassification(t *testing.T) {
	for _, text := range []string{
		"API Error: Connection closed before the response finished",
		"Connection closed",
		"Cut off mid-stream while waiting for the model",
		"response ended prematurely",
		"stream ended unexpectedly",
		"unexpected EOF",
	} {
		if !Temporary(text) {
			t.Errorf("stream cutoff is not temporary: %q", text)
		}
		if !UpstreamServerError(text) {
			t.Errorf("stream cutoff is not an upstream failure: %q", text)
		}
		if !GatewayOrUpstreamFailure(text) {
			t.Errorf("stream cutoff is not gateway/upstream fallback evidence: %q", text)
		}
	}
}
