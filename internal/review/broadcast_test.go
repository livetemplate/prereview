package review

import "testing"

// recordingPublisher records the topic and action of each Publish.
type recordingPublisher struct{ topics, actions []string }

func (r *recordingPublisher) Publish(topic, action string, _ map[string]interface{}) error {
	r.topics = append(r.topics, topic)
	r.actions = append(r.actions, action)
	return nil
}

// broadcast publishes to the topic every tab subscribes to in Mount, and is a
// no-op before the live handler is wired. That every browser receives it is
// TestE2E_LLMStatusTwoBrowsers's job.
func TestBroadcast_PublishesToReviewTopic(t *testing.T) {
	c := &PrereviewController{}
	c.broadcast("CommentsChanged") // no publisher yet: must not panic

	pub := &recordingPublisher{}
	c.SetLive(pub)
	c.broadcast("CommentsChanged")
	if len(pub.actions) != 1 || pub.topics[0] != ReviewTopic || pub.actions[0] != "CommentsChanged" {
		t.Fatalf("published %v to %v, want CommentsChanged to %q", pub.actions, pub.topics, ReviewTopic)
	}
}
