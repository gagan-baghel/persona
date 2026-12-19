package launchadapt

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/launch"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestToModelPolicyModeBoundaries(t *testing.T) {
	listed := []proto.ChannelModel{{Canonical: "listed-model"}}
	discover := &proto.ModelDiscover{Path: "/v1/models"}

	tests := []struct {
		name   string
		policy *proto.ModelPolicy
		models []proto.ChannelModel
		want   launch.ModelPolicy
	}{
		{
			name: "nil policy without listed models defaults to passthrough",
			want: launch.ModelPolicyPassthrough(),
		},
		{
			name:   "nil policy with listed models keeps the legacy fixed default",
			models: listed,
			want:   launch.ModelPolicyFixed(),
		},
		{
			name:   "empty mode without listed models defaults to passthrough",
			policy: &proto.ModelPolicy{},
			want:   launch.ModelPolicyPassthrough(),
		},
		{
			name:   "empty mode with listed models keeps the legacy fixed default",
			policy: &proto.ModelPolicy{},
			models: listed,
			want:   launch.ModelPolicyFixed(),
		},
		{
			name:   "unknown mode without listed models keeps the legacy passthrough default",
			policy: &proto.ModelPolicy{Mode: proto.ModelPolicyMode("allowlist")},
			want:   launch.ModelPolicyPassthrough(),
		},
		{
			name:   "unknown mode with listed models keeps the legacy fixed default",
			policy: &proto.ModelPolicy{Mode: proto.ModelPolicyMode("allowlist")},
			models: listed,
			want:   launch.ModelPolicyFixed(),
		},
		{
			name:   "explicit fixed without listed models stays fixed",
			policy: &proto.ModelPolicy{Mode: proto.ModelPolicyFixed},
			want:   launch.ModelPolicyFixed(),
		},
		{
			name:   "explicit fixed with listed models stays fixed",
			policy: &proto.ModelPolicy{Mode: proto.ModelPolicyFixed},
			models: listed,
			want:   launch.ModelPolicyFixed(),
		},
		{
			name:   "explicit passthrough without listed models stays passthrough",
			policy: &proto.ModelPolicy{Mode: proto.ModelPolicyPassthrough},
			want:   launch.ModelPolicyPassthrough(),
		},
		{
			name:   "explicit passthrough with listed models stays passthrough",
			policy: &proto.ModelPolicy{Mode: proto.ModelPolicyPassthrough},
			models: listed,
			want:   launch.ModelPolicyPassthrough(),
		},
		{
			name:   "discovery without an explicit mode stays discover",
			policy: &proto.ModelPolicy{Discover: discover},
			models: listed,
			want:   launch.ModelPolicyDiscover(),
		},
		{
			name:   "fixed with discovery stays discover",
			policy: &proto.ModelPolicy{Mode: proto.ModelPolicyFixed, Discover: discover},
			models: listed,
			want:   launch.ModelPolicyDiscover(),
		},
		{
			name:   "passthrough with discovery keeps passthrough",
			policy: &proto.ModelPolicy{Mode: proto.ModelPolicyPassthrough, Discover: discover},
			models: listed,
			want:   launch.ModelPolicyPassthrough(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toModelPolicy(tt.policy, tt.models)
			if got != tt.want {
				t.Fatalf("toModelPolicy() = %s, want %s", modelPolicyName(got), modelPolicyName(tt.want))
			}
		})
	}
}

func modelPolicyName(p launch.ModelPolicy) string {
	switch p {
	case launch.ModelPolicyFixed():
		return "fixed"
	case launch.ModelPolicyPassthrough():
		return "passthrough"
	case launch.ModelPolicyDiscover():
		return "discover"
	default:
		return "unset"
	}
}
