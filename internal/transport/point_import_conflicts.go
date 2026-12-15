package transport

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

// Three bound arguments per candidate keeps each batch below even SQLite's
// older 999-parameter limit. Only validated rows participate in the lookup.
const pointImportConflictBatchSize = 200

type pointImportConflictQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func markPointImportConflicts(ctx context.Context, db pointImportConflictQueryer, report *pointImportReport) error {
	codes, sources := make(map[string]bool), make(map[string]bool)
	batch := make([]int, 0, pointImportConflictBatchSize)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		conflicts, err := lookupPointImportConflicts(ctx, db, report.Rows, batch)
		if err != nil {
			return err
		}
		// Keep original row order. A skipped or invalid row must not reserve a
		// code/address that a subsequent valid row could use.
		for i, index := range batch {
			p := &report.Rows[index]
			code := strings.ToLower(p.Code)
			source := p.ConnectionID + "\x00" + p.SourceKey
			if conflicts[i] || codes[code] || sources[source] {
				p.Status = "conflict"
				p.Message = "代码或源地址冲突，默认跳过"
				report.Conflicts++
				continue
			}
			codes[code], sources[source] = true, true
		}
		batch = batch[:0]
		return nil
	}
	for i := range report.Rows {
		if report.Rows[i].Status != "ready" {
			continue
		}
		batch = append(batch, i)
		if len(batch) == cap(batch) {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}

func lookupPointImportConflicts(ctx context.Context, db pointImportConflictQueryer, candidates []importPoint, batch []int) ([]bool, error) {
	var statement strings.Builder
	statement.WriteString("WITH candidate(ord,code,conn,source) AS (VALUES ")
	args := make([]any, 0, len(batch)*3)
	for ordinal, index := range batch {
		if ordinal > 0 {
			statement.WriteByte(',')
		}
		// Ordinals are generated here; user-controlled values are all bound.
		statement.WriteByte('(')
		statement.WriteString(strconv.Itoa(ordinal))
		statement.WriteString(",?,?,?)")
		p := &candidates[index]
		args = append(args, p.Code, p.ConnectionID, p.SourceKey)
	}
	statement.WriteString(`) SELECT ord,
		EXISTS(SELECT 1 FROM points p WHERE p.code=c.code COLLATE NOCASE)
		OR EXISTS(SELECT 1 FROM points p WHERE p.connection_id=c.conn AND p.source_key=c.source AND p.archived=0)
		FROM candidate c`)
	rows, err := db.QueryContext(ctx, statement.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]bool, len(batch))
	count := 0
	for rows.Next() {
		var index int
		var exists bool
		if err := rows.Scan(&index, &exists); err != nil {
			return nil, err
		}
		if index < 0 || index >= len(result) {
			return nil, fmt.Errorf("point preview lookup returned invalid ordinal %d", index)
		}
		result[index] = exists
		count++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if count != len(batch) {
		return nil, fmt.Errorf("point preview lookup returned %d of %d rows", count, len(batch))
	}
	return result, nil
}
