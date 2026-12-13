package collector

import (
	"testing"
	"time"
)

// TestMQTTIsDuplicateQoS0NeverDeduped proves the P0 fix: a QoS 0 message has no
// DUP bit, so two same-value deliveries within the duplicate window are two
// distinct application events and must both be archived under historyMode=all.
func TestMQTTIsDuplicateQoS0NeverDeduped(t *testing.T) {
	seen := map[string]mqttSeenEntry{}
	now := time.Now().UTC()
	if mqttIsDuplicate(seen, "p", "a/b", 0, false, 0, now) {
		t.Fatal("first QoS 0 message marked duplicate")
	}
	// Same value, same topic, well inside the window, still a fresh event.
	if mqttIsDuplicate(seen, "p", "a/b", 0, false, 0, now.Add(10*time.Millisecond)) {
		t.Fatal("second QoS 0 message wrongly deduplicated")
	}
}

// TestMQTTIsDuplicateDUPFlagOnly proves that only a DUP-flagged redelivery of
// the same packet identifier is suppressed, and a fresh (DUP=false) QoS 1
// delivery with the same content is kept.
func TestMQTTIsDuplicateDUPFlagOnly(t *testing.T) {
	seen := map[string]mqttSeenEntry{}
	now := time.Now().UTC()
	// A fresh QoS 1 delivery is never a duplicate.
	if mqttIsDuplicate(seen, "p", "a/b", 1, false, 7, now) {
		t.Fatal("fresh QoS 1 message marked duplicate")
	}
	// The broker redelivers the same packet identifier with DUP set.
	if !mqttIsDuplicate(seen, "p", "a/b", 1, true, 7, now.Add(20*time.Millisecond)) {
		t.Fatal("DUP redelivery not recognized as duplicate")
	}
	// A different packet identifier with DUP set is a new event.
	if mqttIsDuplicate(seen, "p", "a/b", 1, true, 8, now.Add(30*time.Millisecond)) {
		t.Fatal("distinct packet identifier marked duplicate")
	}
	// After the window expires the same packet identifier is kept again.
	if mqttIsDuplicate(seen, "p", "a/b", 1, true, 7, now.Add(time.Second)) {
		t.Fatal("post-window redelivery wrongly deduplicated")
	}
}

// TestMQTTIsDuplicateNoCrossTopicOrPointConfusion proves identity is scoped to
// point and concrete topic: identical content on a different topic or a
// different point is never a duplicate.
func TestMQTTIsDuplicateNoCrossTopicOrPointConfusion(t *testing.T) {
	seen := map[string]mqttSeenEntry{}
	now := time.Now().UTC()
	if mqttIsDuplicate(seen, "p", "a/b", 1, false, 9, now) {
		t.Fatal("first message marked duplicate")
	}
	// The broker redelivers the same packet identifier with DUP set: a dup.
	if !mqttIsDuplicate(seen, "p", "a/b", 1, true, 9, now.Add(time.Millisecond)) {
		t.Fatal("DUP redelivery not recognized")
	}
	// Same point, different topic, same identifier: not a dup.
	if mqttIsDuplicate(seen, "p", "a/c", 1, true, 9, now.Add(2*time.Millisecond)) {
		t.Fatal("cross-topic message confused with redelivery")
	}
	// Different point, same topic, same identifier: not a dup.
	if mqttIsDuplicate(seen, "q", "a/b", 1, true, 9, now.Add(3*time.Millisecond)) {
		t.Fatal("cross-point message confused with redelivery")
	}
}
