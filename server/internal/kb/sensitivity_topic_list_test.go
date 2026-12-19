package kb

import (
	"testing"
	"time"
)

func TestTopicListWithPointsCarriesSensitivity(t *testing.T) {
	e := testEngine(t, nil)
	create := true
	if _, err := e.ApplyUser(KindTopic, "topic-health", UserUpdate{
		Update:              Update{Name: "Health"},
		Create:              &create,
		SensitiveCategories: []string{"health"},
	}); err != nil {
		t.Fatal(err)
	}

	e.Store.topicMu.Lock()
	topic, ok := e.Store.Topic("topic-health")
	if !ok {
		e.Store.topicMu.Unlock()
		t.Fatal("topic missing after create")
	}
	points, err := e.Store.topicFile(topic.Slug)
	if err == nil {
		points.Points = []TopicPoint{{Text: "Private health note"}}
		err = e.Store.writeTopic(topic, points, time.Now().UTC())
	}
	e.Store.topicMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	entries := e.List(KindTopic, "")
	var row *Entry
	for i := range entries {
		if entries[i].ID == topic.Slug {
			row = &entries[i]
		}
	}
	if row == nil || !row.Sensitive || row.Category != "health" {
		t.Fatalf("listed topic sensitivity = %+v, want sensitive health", row)
	}
	hideAll := func(sensitive bool, category string) bool { return sensitive }
	if got := FilterVisibleSensitive(entries, hideAll); len(got) != 0 {
		t.Fatalf("sensitive topic remained visible: %+v", got)
	}
	allowHealth := func(sensitive bool, category string) bool { return sensitive && category != "health" }
	if got := FilterVisibleSensitive(entries, allowHealth); len(got) != 1 || got[0].ID != topic.Slug {
		t.Fatalf("health grant topic visibility = %+v, want the single topic", got)
	}
}
