package historian

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

type historyMatrixReader map[string][]Sample

func (h historyMatrixReader) Query(ctx context.Context, id, typ string, start, end int64, limit int) ([]Sample, bool, error) {
	return (rangeReader{rows: h[id]}).Query(ctx, id, typ, start, end, limit)
}

type matrixPage struct {
	Data struct {
		Items []struct {
			PointID string
			Samples []struct {
				Time                string
				SourceTime          string
				ReceivedTime        string
				Quality             string
				Value               *float64
				GoodCount, BadCount int
			}
		}
		NextCursor string
		Truncated  bool
	}
}

func TestHistoryReadEndpointsAcrossPointAndRowLimits(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("CREATE TABLE points(id TEXT PRIMARY KEY,name TEXT,unit TEXT,type TEXT)"); err != nil {
		t.Fatal(err)
	}
	const startMS int64 = 1735689600000
	instant := func(offset int) time.Time { return time.UnixMilli(startMS + int64(offset)).UTC() }
	sample := func(offset int) Sample {
		ts := instant(offset).UnixMilli()
		return Sample{TimeMS: ts, ReceivedMS: ts + 2, SourceMS: ts, Quality: "good", Value: float64(offset)}
	}
	var ids []string
	reader := historyMatrixReader{}
	for i := 0; i < 21; i++ {
		id := fmt.Sprintf("%032x", i+1)
		ids = append(ids, id)
		if _, err = db.Exec("INSERT INTO points VALUES(?,?,?,?)", id, "演练点"+strconv.Itoa(i), "kPa", "float64"); err != nil {
			t.Fatal(err)
		}
		v := sample(0)
		v.Value = float64(i)
		reader[id] = []Sample{v}
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	registerHistoryReadEndpoints(router.Group("/api/v1"), db, func() historyReader { return reader })
	raw := "/api/v1/values/history"
	export := raw + "/export"
	post := func(path string, req historyRequest, status int) []byte {
		t.Helper()
		body, e := json.Marshal(req)
		if e != nil {
			t.Fatal(e)
		}
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s mode=%s points=%d limit=%d: got %d want %d: %.200s", path, req.Mode, len(req.PointIDs), req.Limit, w.Code, status, w.Body.String())
		}
		if status != 200 && w.Header().Get("Content-Disposition") != "" {
			t.Fatal("failed query returned a partial download")
		}
		return w.Body.Bytes()
	}
	query := func(req historyRequest) matrixPage {
		t.Helper()
		var page matrixPage
		if e := json.Unmarshal(post(raw, req, 200), &page); e != nil {
			t.Fatal(e)
		}
		if page.Data.Truncated != (page.Data.NextCursor != "") {
			t.Fatal("cursor and truncated disagree")
		}
		return page
	}
	records := func(req historyRequest) [][]string {
		t.Helper()
		rows, e := csv.NewReader(bytes.NewReader(post(export, req, 200))).ReadAll()
		if e != nil || len(rows) == 0 || len(rows[0]) != 10 {
			t.Fatalf("invalid CSV: %v", e)
		}
		return rows[1:]
	}
	base := historyRequest{PointIDs: ids[:1], Start: instant(0), End: instant(10000), Mode: "raw", Limit: 10000}
	for _, n := range []int{1, 20, 21} {
		for _, limit := range []int{1, 10000, 10001} {
			req := base
			req.PointIDs = ids[:n]
			req.Limit = limit
			if n > 20 || limit > 10000 {
				post(raw, req, 400)
				post(export, req, 400)
				req.Mode = "aggregate"
				req.Aggregation = "avg"
				req.BucketMS = 10000
				post(raw, req, 400)
				continue
			}
			if n > limit {
				post(export, req, 413)
			} else if got := len(records(req)); got != n {
				t.Fatalf("want %d CSV rows, got %d", n, got)
			}
			// A one-row page crossing a point boundary must start the next
			// point at the original lower bound, not at the last point's time.
			seen := 0
			for {
				page := query(req)
				if len(page.Data.Items) == 0 || len(page.Data.Items) > req.Limit {
					t.Fatalf("empty or oversized page: %d", len(page.Data.Items))
				}
				for _, item := range page.Data.Items {
					if seen >= n || item.PointID != ids[seen] || len(item.Samples) != 1 || item.Samples[0].Value == nil || *item.Samples[0].Value != float64(seen) {
						t.Fatalf("wrong point or value at index %d", seen)
					}
					seen++
				}
				if !page.Data.Truncated {
					break
				}
				req.Cursor = page.Data.NextCursor
			}
			if seen != n {
				t.Fatalf("received %d/%d points", seen, n)
			}
		}
	}
	// Reordering the same two points is also a different query.
	ordered := base
	ordered.Limit = 1
	ordered.PointIDs = ids[:2]
	ordered.Cursor = query(ordered).Data.NextCursor
	if ordered.Cursor == "" {
		t.Fatal("missing cross-point cursor")
	}
	reversed := ordered
	reversed.PointIDs = []string{ids[1], ids[0]}
	post(raw, reversed, 400)
	if resumed := query(ordered).Data.Items; len(resumed) != 1 || resumed[0].PointID != ids[1] {
		t.Fatal("valid original cursor must still work")
	}
	// 10,001 matching samples, one further sample at the exclusive end.
	rows := make([]Sample, 10002)
	for i := range rows {
		rows[i] = sample(i)
	}
	reader[ids[0]] = rows
	atLimit := records(base)
	if len(atLimit) != 10000 {
		t.Fatalf("CSV rows %d", len(atLimit))
	}
	page := query(base)
	if page.Data.Truncated || len(page.Data.Items) != 1 || len(page.Data.Items[0].Samples) != 10000 {
		t.Fatal("10,000 exactly should fit without a cursor")
	}
	for i, s := range page.Data.Items[0].Samples {
		row := atLimit[i]
		if row[0] != ids[0] || row[4] != s.Time || row[5] != s.SourceTime || row[6] != s.ReceivedTime || row[7] != s.Quality || row[9] != strconv.Itoa(i) || s.Value == nil || *s.Value != float64(i) || s.Time != instant(i).Format(time.RFC3339Nano) {
			t.Fatalf("CSV / JSON disagreement at row %d", i)
		}
	}
	req := base
	req.End = instant(10001)
	post(export, req, 413)
	page = query(req)
	if !page.Data.Truncated || len(page.Data.Items) != 1 || len(page.Data.Items[0].Samples) != 10000 {
		t.Fatal("10,001 samples should produce a second page")
	}
	req.Cursor = page.Data.NextCursor
	// Newer data inserted between requests must not expand the old time window.
	reader[ids[0]] = append(rows, sample(10002))
	tail := query(req)
	if tail.Data.Truncated || len(tail.Data.Items) != 1 || len(tail.Data.Items[0].Samples) != 1 || tail.Data.Items[0].Samples[0].Time != instant(10000).Format(time.RFC3339Nano) {
		t.Fatal("fixed upper bound was not preserved")
	}
	for _, change := range []func(*historyRequest){
		func(r *historyRequest) { r.PointIDs = ids[1:2] },
		func(r *historyRequest) { r.Start = instant(1) },
		func(r *historyRequest) { r.End = instant(10002) },
		func(r *historyRequest) { r.Limit = 1 },
		func(r *historyRequest) { r.Mode = "aggregate"; r.Aggregation = "avg"; r.BucketMS = 1000 },
	} {
		bad := req
		change(&bad)
		post(raw, bad, 400)
	}
	post(export, req, 400)
	for _, end := range []int{-1, 0} {
		invalid := base
		invalid.End = instant(end)
		post(raw, invalid, 400)
		post(export, invalid, 400)
	}
	// The same three rows must stay aligned as raw, aggregate and CSV:
	// bad/null is retained for accounting, not included in the average.
	values := []Sample{sample(0), sample(1), sample(2)}
	values[1].Value = nil
	values[1].Quality = "bad"
	reader[ids[0]] = values
	short := base
	short.End = instant(3)
	samples := query(short).Data.Items[0].Samples
	tab := records(short)
	if len(samples) != 3 || len(tab) != 3 || samples[1].Value != nil || samples[1].Quality != "bad" || tab[1][7] != "bad" || tab[1][9] != "" || tab[0][9] != "0" {
		t.Fatal("quality, zero or null changed during export")
	}
	short.Mode = "aggregate"
	short.Aggregation = "avg"
	short.BucketMS = 3
	agg := query(short).Data.Items[0].Samples
	if len(agg) != 1 || agg[0].GoodCount != 2 || agg[0].BadCount != 1 || agg[0].Value == nil || *agg[0].Value != 1 {
		t.Fatalf("aggregate mismatch: %+v", agg)
	}
}
