package historian

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"time"

	"github.com/gin-gonic/gin"
)

var errAggregateInvalid = errors.New("invalid aggregation")
var errAggregateLimit = errors.New("aggregation limit exceeded")

type aggregateBucket struct {
	TimeMS int64
	Count  int
	Total  int
	Value  any
	number *big.Rat
	sum    *big.Rat
}

func rational(v any) (*big.Rat, error) {
	switch n := v.(type) {
	case string:
		r, ok := new(big.Rat).SetString(n)
		if ok {
			return r, nil
		}
	case int32:
		return new(big.Rat).SetInt64(int64(n)), nil
	case int64:
		return new(big.Rat).SetInt64(n), nil
	case float32:
		if !math.IsInf(float64(n), 0) && !math.IsNaN(float64(n)) {
			return new(big.Rat).SetFloat64(float64(n)), nil
		}
	case float64:
		if !math.IsInf(n, 0) && !math.IsNaN(n) {
			return new(big.Rat).SetFloat64(n), nil
		}
	}
	return nil, errAggregateInvalid
}
func applyAggregate(b *aggregateBucket, s Sample, op, typ string) error {
	if s.Quality != "good" || s.Value == nil {
		return nil
	}
	numeric := typ != "bool" && typ != "text"
	var num *big.Rat
	var e error
	if numeric {
		num, e = rational(s.Value)
		if e != nil {
			return e
		}
	}
	if b.Count == 0 {
		b.Value = s.Value
		if numeric {
			b.number = new(big.Rat).Set(num)
			b.sum = new(big.Rat).Set(num)
		}
	} else {
		switch op {
		case "last":
			b.Value = s.Value
		case "min":
			if num.Cmp(b.number) < 0 {
				b.Value = s.Value
				b.number.Set(num)
			}
		case "max":
			if num.Cmp(b.number) > 0 {
				b.Value = s.Value
				b.number.Set(num)
			}
		}
		if numeric {
			b.sum.Add(b.sum, num)
		}
	}
	b.Count++
	return nil
}
func bucketValue(b aggregateBucket, op, typ string) (any, error) {
	if op == "count" {
		return b.Count, nil
	}
	if op != "avg" {
		return b.Value, nil
	}
	if b.sum == nil || b.Count == 0 {
		return nil, errAggregateInvalid
	}
	v := new(big.Rat).Quo(b.sum, new(big.Rat).SetInt64(int64(b.Count)))
	if typ == "int64" {
		return v.FloatString(9), nil
	}
	f, _ := v.Float64()
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return nil, errAggregateInvalid
	}
	return f, nil
}

// aggregateHistory streams in bounded chunks and refuses workloads over the raw
// or output budgets instead of returning incomplete buckets.
func aggregateHistory(ctx context.Context, db *sql.DB, reader historyReader, req historyRequest) ([]gin.H, error) {
	start, end := req.Start.UnixMilli(), req.End.UnixMilli()
	if req.Cursor != "" || req.BucketMS < 1 || end <= start || req.Limit < 1 || req.Limit > 10000 || len(req.PointIDs) == 0 || len(req.PointIDs) > 20 {
		return nil, errAggregateInvalid
	}
	switch req.Aggregation {
	case "min", "max", "avg", "first", "last", "count":
	default:
		return nil, errAggregateInvalid
	}
	span := end - start
	if span <= 0 || 1+(span-1)/req.BucketMS > 10000 {
		return nil, errAggregateLimit
	}
	remainingRaw, remainingBuckets := 100000, req.Limit
	items := make([]gin.H, 0, len(req.PointIDs))
	for _, id := range req.PointIDs {
		if _, e := path(id); e != nil {
			return nil, errAggregateInvalid
		}
		var typ string
		e := db.QueryRowContext(ctx, "SELECT type FROM points WHERE id=?", id).Scan(&typ)
		if errors.Is(e, sql.ErrNoRows) {
			return nil, errExportPoint
		}
		if e != nil {
			return nil, e
		}
		if _, e = dataType(typ); e != nil {
			return nil, errAggregateInvalid
		}
		if (typ == "bool" || typ == "text") && req.Aggregation != "first" && req.Aggregation != "last" && req.Aggregation != "count" {
			return nil, errAggregateInvalid
		}
		buckets := map[int64]*aggregateBucket{}
		from := start
		for from < end {
			limit := remainingRaw
			if limit > 10000 {
				limit = 10000
			}
			if limit == 0 {
				limit = 1
			}
			samples, truncated, e := reader.Query(ctx, id, typ, from, end, limit)
			if e != nil {
				return nil, fmt.Errorf("history read: %w", e)
			}
			if len(samples) > remainingRaw {
				return nil, errAggregateLimit
			}
			remainingRaw -= len(samples)
			for _, sample := range samples {
				if sample.TimeMS < from || sample.TimeMS >= end {
					return nil, errAggregateInvalid
				}
				idx := (sample.TimeMS - start) / req.BucketMS
				b := buckets[idx]
				if b == nil {
					b = &aggregateBucket{TimeMS: start + idx*req.BucketMS}
					buckets[idx] = b
				}
				// Every returned row counts toward the bucket total; only good
				// values contribute to the aggregate. This keeps a bucket with
				// only bad samples distinguishable from a missing interval.
				b.Total++
				if e = applyAggregate(b, sample, req.Aggregation, typ); e != nil {
					return nil, e
				}
			}
			if !truncated {
				break
			}
			if len(samples) == 0 {
				return nil, errAggregateInvalid
			}
			if remainingRaw == 0 {
				return nil, errAggregateLimit
			}
			last := samples[len(samples)-1].TimeMS
			if last < from || last == math.MaxInt64 {
				return nil, errAggregateInvalid
			}
			from = last + 1
		}
		keys := make([]int64, 0, len(buckets))
		for key, b := range buckets {
			if b.Total > 0 {
				keys = append(keys, key)
			}
		}
		if len(keys) > remainingBuckets {
			return nil, errAggregateLimit
		}
		remainingBuckets -= len(keys)
		sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
		values := make([]gin.H, 0, len(keys))
		for _, key := range keys {
			b := buckets[key]
			var v any
			if b.Count > 0 {
				v, e = bucketValue(*b, req.Aggregation, typ)
				if e != nil {
					return nil, e
				}
			}
			values = append(values, gin.H{"time": time.UnixMilli(b.TimeMS).UTC().Format(time.RFC3339Nano), "value": v, "count": b.Count, "goodCount": b.Count, "badCount": b.Total - b.Count})
		}
		items = append(items, gin.H{"pointId": id, "samples": values})
	}
	return items, nil
}
