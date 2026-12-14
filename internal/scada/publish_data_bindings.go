package scada

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// PublishWarningBindingPointArchived is confirmable because the pinned version
// keeps its accurate reference. Restoring the point does not require a redraw.
const PublishWarningBindingPointArchived = "BINDING_POINT_ARCHIVED"
const PublishWarningBindingPointType = "BINDING_POINT_TYPE_MISMATCH"

type publishDataBinding struct {
	objectID, property, pointID string
}

// Only flag combinations with an explicit runtime input contract. Unknown
// importer metadata and older binding operations are deliberately left to
// their existing validation and compatibility paths.
func publishPointKind(b Binding) string {
	switch b.Property {
	case "visible", "blink", "flow":
		if b.Op == "bool" && b.TransformScript == "" {
			return "bool"
		}
	case "fill", "stroke":
		switch b.Op {
		case "enumColor":
			return "bool"
		case "rangeColor":
			return "number"
		}
	case "x", "y", "width", "height":
		return "number"
	case "rotation", "opacity", "level":
		if b.Op == "mapRange" {
			return "number"
		}
	case "text":
		if b.Op == "formatNumber" {
			return "number"
		}
	}
	return ""
}

func supportsPublishKind(typ, kind string) bool {
	switch kind {
	case "bool":
		return typ == "bool"
	case "number":
		return typ == "int32" || typ == "float32" || typ == "float64"
	default:
		return true
	}
}

// dataBindingPublishWarnings compares the draft JSON's ordinary data bindings
// against the same pinned version_bindings index used for runtime data access.
// Missing or unexpected entries are structural inconsistencies, not warnings.
// History/popup use dedicated action checks and intentionally do not pass here.
func (s Service) dataBindingPublishWarnings(ctx context.Context, versionID string, scene *Scene) ([]PublishWarning, error) {
	expected := map[publishDataBinding]string{}
	for _, object := range scene.Objects {
		for _, binding := range object.Bindings {
			kind := publishPointKind(binding)
			for _, id := range binding.PointIDs {
				expected[publishDataBinding{object.ID, binding.Property, id}] = kind
			}
		}
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT b.object_id,b.property,b.point_id,p.archived,p.type
		FROM version_bindings b LEFT JOIN points p ON p.id=b.point_id
		WHERE b.version_id=? AND b.property NOT LIKE 'action:%'
		ORDER BY b.object_id,b.property,b.point_id`, versionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var warnings []PublishWarning
	for rows.Next() {
		var b publishDataBinding
		var archived sql.NullInt64
		var typ sql.NullString
		if err := rows.Scan(&b.objectID, &b.property, &b.pointID, &archived, &typ); err != nil {
			return nil, err
		}
		kind, ok := expected[b]
		if !ok {
			return nil, fmt.Errorf("发布拒绝：图元 %s 的 %s 绑定索引包含草稿未声明的测点 %s，请重新保存草稿以重建绑定索引", b.objectID, b.property, b.pointID)
		}
		if !archived.Valid {
			return nil, fmt.Errorf("发布拒绝：图元 %s 的 %s 绑定引用不存在的测点 %s，请重新选择可用测点并保存草稿", b.objectID, b.property, b.pointID)
		}
		delete(expected, b)
		if archived.Int64 != 0 {
			warnings = append(warnings, PublishWarning{Code: PublishWarningBindingPointArchived, ObjectID: b.objectID, PointID: b.pointID,
				Message: fmt.Sprintf("图元 %s 的 %s 绑定引用已归档的测点 %s：确认后可发布，恢复测点前该绑定仍无实时值", b.objectID, b.property, b.pointID)})
		} else if !supportsPublishKind(typ.String, kind) {
			need := "布尔"
			if kind == "number" {
				need = "数值（int32、float32 或 float64）"
			}
			warnings = append(warnings, PublishWarning{Code: PublishWarningBindingPointType, ObjectID: b.objectID, PointID: b.pointID,
				Message: fmt.Sprintf("图元 %s 的 %s 绑定需要%s测点，当前测点类型为 %s。确认后可发布，但此绑定不会用该类型正常更新；运行时使用降级或默认显示。", b.objectID, b.property, need, typ.String)})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(expected) == 0 {
		return warnings, nil
	}

	// Choose the first missing item in scene order. Look up its point only on
	// the error path to distinguish “re-save draft” from “replace missing point”.
	for _, object := range scene.Objects {
		for _, binding := range object.Bindings {
			for _, id := range binding.PointIDs {
				b := publishDataBinding{object.ID, binding.Property, id}
				if _, ok := expected[b]; !ok {
					continue
				}
				var pointID string
				err := s.DB.QueryRowContext(ctx, `SELECT id FROM points WHERE id=?`, id).Scan(&pointID)
				switch {
				case errors.Is(err, sql.ErrNoRows):
					return nil, fmt.Errorf("发布拒绝：图元 %s 的 %s 绑定引用不存在的测点 %s，请重新选择可用测点并保存草稿", b.objectID, b.property, b.pointID)
				case err != nil:
					return nil, err
				default:
					return nil, fmt.Errorf("发布拒绝：图元 %s 的 %s 绑定缺少测点 %s 的版本索引，请重新保存草稿以重建绑定索引", b.objectID, b.property, b.pointID)
				}
			}
		}
	}
	return warnings, nil
}
