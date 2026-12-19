package todolist

import "testing"

func TestRelatedConversationIDs(t *testing.T) {
	type row struct {
		id, origin, convID, supervisor, directionID, partOf string
	}
	rows := []row{
		{id: "t_origin", origin: "conv_a"},
		{id: "t_conv", convID: "conv_a"},
		{id: "t_sup", supervisor: "conv_a"},
		{id: "t_child", origin: "other", partOf: "t_origin"},
		{id: "t_unowned_parent"},
		{id: "t_owned_child", origin: "conv_a", partOf: "t_unowned_parent"},
		{id: "t_other_parent", origin: "conv_b"},
		{id: "t_other_child", origin: "conv_a", partOf: "t_other_parent"},
		{id: "t_other", origin: "conv_b"},
	}
	got := RelatedConversationIDs(rows, "conv_a", func(r row) (string, string, string, string, string, string) {
		return r.id, r.origin, r.convID, r.supervisor, r.directionID, r.partOf
	})
	for _, want := range []string{"t_origin", "t_conv", "t_sup", "t_child", "t_unowned_parent", "t_owned_child", "t_other_child"} {
		if !got[want] {
			t.Fatalf("RelatedConversationIDs missing %s: %+v", want, got)
		}
	}
	for _, unwant := range []string{"t_other_parent", "t_other"} {
		if got[unwant] {
			t.Fatalf("RelatedConversationIDs leaked unrelated todo %s: %+v", unwant, got)
		}
	}
}
