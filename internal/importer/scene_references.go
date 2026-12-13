package importer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"mini-scada/internal/scada"
	"mini-scada/internal/storage/importcommit"
)

// Diagnostic codes for imported actions whose referenced target is absent or
// unusable in the target database. They are warnings: the commit succeeds, the
// action JSON in the immutable scene is preserved, and the operator must fix the
// reference (import the missing screen/point, restore the archived point) before
// navigation/details work at runtime. The action point codes are the same
// constants the publish gate reports, so the import report and the publish
// response cannot drift apart.
const (
	diagNavigationTargetMissing = "NAVIGATION_TARGET_MISSING"
	diagActionPointMissing      = scada.PublishWarningActionPointMissing
	diagActionPointArchived     = scada.PublishWarningActionPointArchived
)

// persistActionReferences records the runtime reference rows derived from a
// committed scene's actions. The editor path (scada.SaveDraft) writes
// version_links for navigate actions; import commits used to skip that step, so
// version_links stayed empty and runtime navigation plus DeleteScreen's inbound
// reference check were both bypassed.
//
// navigate actions only produce a link when the target screen already exists in
// screens.id; otherwise a warning diagnostic is recorded and no link is
// fabricated, because a version_links row with a missing target would violate
// the foreign key and make the import fail for data the operator may still fix.
// history/popup actions reference a point and the editor path stores them as
// version_bindings rows with property "action:<type>" (scada.SaveDraft). Import
// commits must write the same rows whenever the referenced point row exists,
// archived or not: the editor path never consults archived, version restore
// verifies the scene's action references against those rows, and runtime
// detail/history resolve recorded bindings (filtering archived points at query
// time). Skipping the row for an archived point is a permanent asymmetry - after
// the operator restores the point, version restore still rejects the version
// with "historical point reference is missing" and runtime stays NOT_FOUND. Only
// a point that does not exist at all (sql.ErrNoRows) has no row to record, so
// only that case skips the binding and reports ACTION_POINT_MISSING. An archived
// point keeps its binding and reports ACTION_POINT_ARCHIVED as a warning: the
// commit still succeeds and the action becomes usable once the point is
// restored, while the publish gate still requires explicit confirmation.
func persistActionReferences(ctx context.Context, tx *sql.Tx, batchID, importScreenID, versionID string, scene *scada.Scene) error {
	for i := range scene.Objects {
		object := &scene.Objects[i]
		for _, action := range object.Actions {
			switch action.Type {
			case "navigate":
				if action.TargetScreenID == "" {
					continue
				}
				targets, err := importcommit.CountScreensByID(ctx, tx, action.TargetScreenID)
				if err != nil {
					return err
				}
				if targets == 0 {
					message := fmt.Sprintf("图元 %s 的跳转目标画面 %s 不存在：动作已保留，但未建立运行态跳转链接，请人工修正目标画面", object.ID, action.TargetScreenID)
					if err = recordActionDiagnostic(ctx, tx, batchID, importScreenID, object.ID, diagNavigationTargetMissing, message); err != nil {
						return err
					}
					continue
				}
				if err = importcommit.InsertVersionLinkIgnore(ctx, tx, versionID, object.ID, action.TargetScreenID); err != nil {
					return err
				}
			case "history", "popup":
				if action.PointID == "" {
					continue
				}
				archived, err := pointArchived(ctx, tx, action.PointID)
				if errors.Is(err, sql.ErrNoRows) {
					message := fmt.Sprintf("图元 %s 的 %s 动作引用的测点 %s 不存在：动作已保留，未建立测点引用，请人工修正或先导入测点", object.ID, action.Type, action.PointID)
					if err = recordActionDiagnostic(ctx, tx, batchID, importScreenID, object.ID, diagActionPointMissing, message); err != nil {
						return err
					}
					continue
				}
				if err != nil {
					return err
				}
				// The point row exists, so record the same action:<type> binding
				// the editor path writes. This is deliberately independent of the
				// archived flag: the scene JSON keeps the reference either way, and
				// the binding is the only thing version restore and runtime
				// detail/history can resolve once the point is restored.
				property := "action:" + action.Type
				if err = importcommit.InsertVersionBindingIgnore(ctx, tx, versionID, object.ID, property, action.PointID); err != nil {
					return err
				}
				if archived != 0 {
					message := fmt.Sprintf("图元 %s 的 %s 动作引用的测点 %s 已归档：版本绑定已保留，恢复测点后可运行；发布需确认（确认后仍可发布，但运行态在测点恢复前仍不可用）", object.ID, action.Type, action.PointID)
					if err = recordActionDiagnostic(ctx, tx, batchID, importScreenID, object.ID, diagActionPointArchived, message); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}
