package externalbindingadapt_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/externalbinding/externalbindingadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// #26194 follow-up slice: rows persisted before the BuildExternalPath fix stored provider="larkx" with the generic
// source/item shape ({container:{source,larkx}, item:{item,<chat>}} or "<chat>:<topic>"). The adapter must
// canonicalize those legacy wire refs into provider="lark" chat/thread segments so existing watches/bindings match
// the new canonical larkx arrival path without a DB migration being the only path.
func TestLegacyLarkxWireCanonicalization(t *testing.T) {
	const chat = "7600000000000000001"
	const topic = "7710000000000000002"

	for _, tc := range []struct {
		name string
		in   ref
		want []ref
	}{
		{
			name: "legacy source-only larkx with chat item",
			in:   ref{Provider: "larkx", Container: node{Kind: "source", ID: "larkx"}, Item: node{Kind: "item", ID: chat}},
			want: []ref{
				{Provider: "lark", Container: node{Kind: "chat", ID: chat}},
				{Provider: "lark"},
			},
		},
		{
			name: "legacy source larkx with chat:topic item",
			in:   ref{Provider: "larkx", Container: node{Kind: "source", ID: "larkx"}, Item: node{Kind: "item", ID: chat + ":" + topic}},
			want: []ref{
				{Provider: "lark", Container: node{Kind: "chat", ID: chat}, Item: node{Kind: "thread", ID: topic}},
				{Provider: "lark", Container: node{Kind: "chat", ID: chat}},
				{Provider: "lark"},
			},
		},
		{
			name: "legacy bare larkx provider with no segments",
			in:   ref{Provider: "larkx"},
			want: []ref{{Provider: "lark"}},
		},
		{
			name: "already canonical larkx chat/thread keeps segments and only renames provider",
			in:   ref{Provider: "larkx", Container: node{Kind: "chat", ID: chat}, Item: node{Kind: "thread", ID: topic}},
			want: []ref{
				{Provider: "lark", Container: node{Kind: "chat", ID: chat}, Item: node{Kind: "thread", ID: topic}},
				{Provider: "lark", Container: node{Kind: "chat", ID: chat}},
				{Provider: "lark"},
			},
		},
		{
			name: "legacy larkx chat item without topic and explicit channel preserved",
			in:   ref{Provider: "larkx", Channel: "2", Container: node{Kind: "source", ID: "larkx"}, Item: node{Kind: "item", ID: chat}},
			want: []ref{
				{Provider: "lark", Channel: "2", Container: node{Kind: "chat", ID: chat}},
				{Provider: "lark", Channel: "2"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := externalbindingadapt.Path(tc.in)
			if err != nil {
				t.Fatalf("Path: %v", err)
			}
			if !reflectDeepEqual(got, tc.want) {
				t.Fatalf("Path = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// #31663: legacy or explicit provider="larkbridge" refs canonicalize to provider="lark" chat/thread refs.
func TestLegacyLarkbridgeWireCanonicalization(t *testing.T) {
	const chat = "7000000000000000001"
	const topic = "7000000000000000002"

	for _, tc := range []struct {
		name string
		in   ref
		want []ref
	}{
		{
			name: "legacy source larkbridge with numeric chat item",
			in:   ref{Provider: "larkbridge", Container: node{Kind: "source", ID: "larkbridge"}, Item: node{Kind: "item", ID: chat}},
			want: []ref{
				{Provider: "lark", Container: node{Kind: "chat", ID: chat}},
				{Provider: "lark"},
			},
		},
		{
			name: "legacy source larkbridge with chat:topic item",
			in:   ref{Provider: "larkbridge", Container: node{Kind: "source", ID: "larkbridge"}, Item: node{Kind: "item", ID: chat + ":" + topic}},
			want: []ref{
				{Provider: "lark", Container: node{Kind: "chat", ID: chat}, Item: node{Kind: "thread", ID: topic}},
				{Provider: "lark", Container: node{Kind: "chat", ID: chat}},
				{Provider: "lark"},
			},
		},
		{
			name: "already canonical larkbridge chat ref renames provider to lark",
			in:   ref{Provider: "larkbridge", Container: node{Kind: "chat", ID: chat}},
			want: []ref{
				{Provider: "lark", Container: node{Kind: "chat", ID: chat}},
				{Provider: "lark"},
			},
		},
		{
			name: "bare larkbridge provider maps to bare lark",
			in:   ref{Provider: "larkbridge"},
			want: []ref{{Provider: "lark"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := externalbindingadapt.Path(tc.in)
			if err != nil {
				t.Fatalf("Path: %v", err)
			}
			if !reflectDeepEqual(got, tc.want) {
				t.Fatalf("Path = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func reflectDeepEqual(a, b []assistantwire.ExternalRef) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
