package cardpolicy

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/dialogwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestOwnerAuthLinkQuestionDetection(t *testing.T) {
	now := time.Now().UTC()
	cases := []struct {
		name string
		ix   proto.Interaction
		want bool
	}{
		{
			name: "oauth authorize question",
			ix: proto.Interaction{
				Kind: proto.IxQuestion, CreatedAt: now,
				Questions: []proto.Question{{
					Header:   "Authorization Required",
					Question: "Open the link to complete authorization (expires in 5 min): https://auth.example.com/oauth/authorize?state=abc",
					Options:  []proto.QuestionOption{{Label: "Authorized"}},
				}},
			},
			want: true,
		},
		{
			name: "sso login terminal dialog",
			ix: proto.Interaction{
				Kind: proto.IxScreen, CreatedAt: now,
				Dialog: &dialogwire.Dialog{
					Question: "Visit https://sso.example.com/login?next=/workspace to sign in",
				},
			},
			want: true,
		},
		{
			name: "device flow hint with generic url",
			ix: proto.Interaction{
				Kind: proto.IxQuestion, CreatedAt: now,
				Questions: []proto.Question{{
					Question: "Open in browser to complete authorization: https://portal.example.com/verify?code=1234",
				}},
			},
			want: true,
		},
		{
			name: "ordinary question with documentation url",
			ix: proto.Interaction{
				Kind: proto.IxQuestion, CreatedAt: now,
				Questions: []proto.Question{{
					Question: "Should we follow https://docs.example.com/guide/migration for this refactor?",
					Options:  []proto.QuestionOption{{Label: "Yes"}, {Label: "No"}},
				}},
			},
			want: false,
		},
		{
			name: "ordinary question without url",
			ix: proto.Interaction{
				Kind: proto.IxQuestion, CreatedAt: now,
				Questions: []proto.Question{{
					Question: "Which branch should we target?",
					Options:  []proto.QuestionOption{{Label: "main"}},
				}},
			},
			want: false,
		},
		{
			name: "permission card with auth url is not bypassed",
			ix: proto.Interaction{
				Kind: proto.IxPermission, CreatedAt: now,
				Reason: "curl https://auth.example.com/oauth/authorize?state=abc",
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := OwnerAuthLinkQuestion(tc.ix); got != tc.want {
				t.Fatalf("OwnerAuthLinkQuestion() = %v, want %v", got, tc.want)
			}
		})
	}
}
