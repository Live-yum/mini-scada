package transport

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStreamScratchShrinkAndReorder(t *testing.T) {
	s, ids := streamCollectorTestServer(t, 2)
	var scratch streamScratch
	first := s.projectStreamItems(ids, &scratch)
	anchor := first[0].anchor()
	if !anchor.exists || first[0].quality != "good" {
		t.Fatalf("expected the first simulator point: %v", first[0].quality)
	}
	second := s.projectStreamItems([]string{ids[1]}, &scratch)
	if len(second) != 1 || second[0].id != ids[1] || second[0].quality != "good" {
		t.Fatalf("incorrect point after shrinking: %+v", second)
	}
	if tail := scratch.items[:2][1]; tail.wire != nil || tail.id != "" {
		t.Fatal("projection retained an unsubscribed point")
	}
	if tail := scratch.latest[:2][1]; tail.PointID != "" || tail.Value != nil {
		t.Fatal("latest buffer retained an unsubscribed point")
	}
	again := s.projectStreamItems([]string{ids[1], ids[0]}, &scratch)
	blob, err := json.Marshal(streamWires(again))
	if err != nil || strings.Index(string(blob), ids[1]) >= strings.Index(string(blob), ids[0]) || !strings.Contains(string(blob), ids[1]) {
		t.Fatalf("incorrect serialized order after resubscription: %s (%v)", blob, err)
	}
	if anchor.changed(&again[1]) {
		t.Fatal("reusing the scratch buffer changed an independent comparison anchor")
	}
}

func BenchmarkStreamProjectionScratch1000(b *testing.B) {
	s, ids := streamCollectorTestServer(b, 1000)
	for _, reuse := range []bool{false, true} {
		name := "fresh"
		if reuse {
			name = "reuse"
		}
		b.Run(name, func(b *testing.B) {
			var scratch streamScratch
			first := s.projectStreamItems(ids, &scratch)
			previous := make(map[string]streamPrev, len(first))
			for i := range first {
				previous[first[i].id] = first[i].anchor()
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if !reuse {
					scratch = streamScratch{}
				}
				items := s.projectStreamItems(ids, &scratch)
				for j := range items {
					if previous[items[j].id].changed(&items[j]) {
						b.Fatalf("unexpected change for %s", items[j].id)
					}
				}
			}
		})
	}
}
