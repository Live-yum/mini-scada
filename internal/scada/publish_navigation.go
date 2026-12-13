package scada

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// navigationPreflightBatch caps SQL arguments independently from the scene's
// object limit. Repeated menu links to one target still contribute findings
// per object, but only one target row is read.
const navigationPreflightBatch = 128

func readNavigationTargetBatch(ctx context.Context, db versionQueryer, targets []string, states map[string]bool) error {
	args := make([]any, len(targets))
	for i, target := range targets {
		args[i] = target
	}
	placeholders := strings.Repeat("?,", len(args)-1) + "?"
	rows, err := db.QueryContext(ctx, "SELECT id,published_version_id FROM screens WHERE id IN ("+placeholders+")", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var published sql.NullString
		if err = rows.Scan(&id, &published); err != nil {
			return err
		}
		states[id] = published.Valid
	}
	return rows.Err()
}

func navigationPublishWarnings(ctx context.Context, db versionQueryer, scene *Scene) ([]PublishWarning, error) {
	targets := make([]string, 0)
	seen := make(map[string]struct{})
	for _, object := range scene.Objects {
		for _, action := range object.Actions {
			if action.Type != "navigate" {
				continue
			}
			if _, ok := seen[action.TargetScreenID]; !ok {
				seen[action.TargetScreenID] = struct{}{}
				targets = append(targets, action.TargetScreenID)
			}
		}
	}
	states := make(map[string]bool, len(targets))
	for start := 0; start < len(targets); start += navigationPreflightBatch {
		end := min(start+navigationPreflightBatch, len(targets))
		if err := readNavigationTargetBatch(ctx, db, targets[start:end], states); err != nil {
			return nil, err
		}
	}

	// Report the same object in the same draft order as the old per-link
	// checks. A missing target remains fatal regardless of confirmation.
	warnings := make([]PublishWarning, 0)
	for _, object := range scene.Objects {
		for _, action := range object.Actions {
			if action.Type != "navigate" {
				continue
			}
			published, exists := states[action.TargetScreenID]
			if !exists {
				return nil, fmt.Errorf("发布拒绝：图元 %s 的跳转目标 %s 不存在", object.ID, action.TargetScreenID)
			}
			if !published {
				warnings = append(warnings, PublishWarning{Code: "UNPUBLISHED_NAVIGATE_TARGET", Message: "跳转目标尚未发布，确认后可发布但链接暂时不可用", ObjectID: object.ID})
			}
		}
	}
	return warnings, nil
}
