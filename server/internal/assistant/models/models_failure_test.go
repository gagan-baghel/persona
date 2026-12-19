package models

import (
	"testing"
)

func TestGatewayMessagePrecedenceAndBoundedFallback(t *testing.T) {
	for _, tc := range []struct {
		name, raw, want string
	}{
		{
			name: "deeper message wins",
			raw:  `{"message":"top-level","error":{"message":"nested","error":{"message":"deeper"}}}`,
			want: "deeper",
		},
		{
			name: "deeper string error wins",
			raw:  `{"message":"top-level","error":{"code":"model_not_found","message":"nested","error":"model missing"}}`,
			want: "model missing",
		},
		{
			name: "nested message beats top-level",
			raw:  `{"message":"top-level","error":{"message":"nested"}}`,
			want: "nested",
		},
		{
			name: "string error beats top-level",
			raw:  `{"message":"top-level","error":"string error"}`,
			want: "string error",
		},
		{name: "top-level message", raw: `{"message":"top-level"}`, want: "top-level"},
		{name: "non-JSON fallback", raw: `<html>synthetic failure</html>`, want: `<html>synthetic failure</html>`},
		{
			name: "recognized JSON without message falls back",
			raw:  `{"error":{"code":"future_code"}}`,
			want: `{"error":{"code":"future_code"}}`,
		},
		{
			name: "nesting is bounded",
			raw:  `{"error":{"error":{"error":{"message":"too deep"}}}}`,
			want: `{"error":{"error":{"error":{"message":"too deep"}}}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := gatewayMessage([]byte(tc.raw)); got != tc.want {
				t.Fatalf("gatewayMessage() = %q, want %q", got, tc.want)
			}
		})
	}
}
