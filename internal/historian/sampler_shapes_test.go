package historian

import (
	"context"
	"testing"
)

// Bench only the production transaction, not fixture creation or queue reset.
// Keep one eligible row in the sparse case to expose over-eager allocation.
func BenchmarkSamplerInputShapes(b *testing.B) {
	for _, shape := range []struct {
		name        string
		n, eligible int
	}{
		{"one", 1, 1}, {"two", 2, 2}, {"eight", 8, 8}, {"full", 32, 32}, {"two_groups", 64, 64},
		{"wide", 256, 256}, {"max", 1000, 1000}, {"sparse", 256, 1}, {"filtered", 256, 0},
	} {
		b.Run(shape.name, func(b *testing.B) {
			db, q := openBatchQueue(b)
			const id = "0123456789abcdef0123456789abcdef"
			if _, err := db.Exec("UPDATE points SET id=? WHERE id=?", id, batchTestPointID); err != nil {
				b.Fatal(err)
			}
			ctx := context.Background()
			if err := q.Reconcile(ctx); err != nil {
				b.Fatal(err)
			}
			s := Sampler{Queue: q}
			requests := make([]SampleRequest, shape.n)
			for i := range requests {
				requests[i] = requestSample(id, "good", int64(i+1))
				requests[i].Policy.Mode = "all"
				if i >= shape.eligible {
					requests[i].Policy.Mode = "off"
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				got, err := s.AcceptBatch(ctx, requests)
				b.StopTimer()
				if err != nil || len(got) != shape.n {
					b.Fatalf("results %d: %v", len(got), err)
				}
				for j, r := range got {
					if r.Accepted != (j < shape.eligible) || r.Err != nil {
						b.Fatalf("result %d: %+v", j, r)
					}
				}
				res, err := db.Exec("DELETE FROM history_outbox")
				if err != nil {
					b.Fatal(err)
				}
				n, err := res.RowsAffected()
				if err != nil || int(n) != shape.eligible {
					b.Fatalf("rows %d: %v", n, err)
				}
				if err = q.Reconcile(ctx); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
			}
		})
	}
}
