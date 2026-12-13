package scada

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"mini-scada/internal/assets/lifecycle"
)

// PublishCheck is a read-only finding set for one exact stored draft.
// The result never authorizes publication or bypasses a subsequent CAS.
type PublishCheck struct {
	DraftVersionID string           `json:"draftVersionId"`
	ScreenVersion  int              `json:"screenVersion"`
	Warnings       []PublishWarning `json:"warnings"`
}

type publishPlan struct {
	versionID string
	scene     *Scene
	warnings  []PublishWarning
	hasAssets bool
}

func (s Service) preparePublish(ctx context.Context, id string, expected int) (publishPlan, error) {
	var raw, versionID string
	err := s.DB.QueryRowContext(ctx, `SELECT v.id,v.scene_json FROM screens s JOIN screen_versions v ON v.id=s.draft_version_id WHERE s.id=? AND s.version=? AND v.screen_id=s.id`, id, expected).Scan(&versionID, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return publishPlan{}, ErrConflict
	}
	if err != nil {
		return publishPlan{}, err
	}
	scene, err := Validate([]byte(raw))
	if err != nil {
		return publishPlan{}, err
	}
	// D09: reject scenes the runtime cannot serve before any warning or switch.
	if err = validateRuntimeCapacity(scene); err != nil {
		return publishPlan{}, err
	}
	navigateWarnings, err := navigationPublishWarnings(ctx, s.DB, scene)
	if err != nil {
		return publishPlan{}, err
	}
	// Read immutable version references once for the preflight. The eventual
	// publication still re-reads and verifies asset bytes under the lock.
	images, err := listVersionImages(ctx, s.DB, versionID)
	if err != nil {
		return publishPlan{}, err
	}
	if err := checkDeclaredPublishAssets(scene.Assets, images); err != nil {
		return publishPlan{}, err
	}
	bindingWarnings, err := s.dataBindingPublishWarnings(ctx, versionID, scene)
	if err != nil {
		return publishPlan{}, err
	}
	actionWarnings, err := s.actionPointWarnings(versionID, scene)
	if err != nil {
		return publishPlan{}, err
	}
	warnings := append(append(navigateWarnings, bindingWarnings...), actionWarnings...)
	if warning := mgpSourceReviewWarning([]byte(raw)); warning != nil {
		warnings = append(warnings, *warning)
	}
	for _, object := range scene.Objects {
		if object.Type == "placeholder" {
			warnings = append(warnings, PublishWarning{Code: "PLACEHOLDER_OBJECT", Message: "画面包含占位图元，请确认可接受", ObjectID: object.ID})
		} else if len(object.Bindings) == 0 && len(object.Actions) == 0 {
			warnings = append(warnings, PublishWarning{Code: "UNBOUND_OBJECT", Message: "图元未绑定测点或动作", ObjectID: object.ID})
		}
	}
	return publishPlan{versionID: versionID, scene: scene, warnings: warnings, hasAssets: len(images) != 0 || len(scene.Assets) != 0}, nil
}

// checkDeclaredPublishAssets preserves the first missing hash in scene order.
// References for other drafts can't appear in images; listVersionImages is
// scoped by version. The locked MIME, kind and byte-integrity checks remain
// authoritative and are not replaced by this presence check.
func checkDeclaredPublishAssets(assets []SceneAsset, images []versionImage) error {
	if len(assets) == 0 {
		return nil
	}
	hashes := make(map[string]struct{}, len(images))
	for _, image := range images {
		hashes[image.hash] = struct{}{}
	}
	for _, asset := range assets {
		if _, found := hashes[asset.Hash]; !found {
			return fmt.Errorf("发布拒绝：画面资源 %s 缺失", asset.Hash)
		}
	}
	return nil
}

// CheckDraftPublication uses the same publication preflight and verifies files
// without moving the published pointer, touching tokens or notifying viewers.
// Check again at the end so a slow asset verification cannot return a clean
// finding set for a draft that was replaced while the caller was waiting.
func (s Service) CheckDraftPublication(ctx context.Context, id string, expected int) (PublishCheck, error) {
	plan, err := s.preparePublish(ctx, id, expected)
	if err != nil {
		return PublishCheck{}, err
	}
	err = s.withVerifiedPublishAssets(ctx, plan, func() error {
		var found int
		err := s.DB.QueryRowContext(ctx, "SELECT 1 FROM screens WHERE id=? AND version=? AND draft_version_id=?", id, expected, plan.versionID).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		return err
	})
	if err != nil {
		return PublishCheck{}, err
	}
	return PublishCheck{DraftVersionID: plan.versionID, ScreenVersion: expected, Warnings: plan.warnings}, nil
}

func (s Service) withVerifiedPublishAssets(ctx context.Context, plan publishPlan, finish func() error) error {
	if !plan.hasAssets {
		return finish()
	}
	if s.AssetRoot == "" {
		return errors.New("发布拒绝：画面资源不可用；请检查数据目录后重试")
	}
	err := lifecycle.WithLock(ctx, s.AssetRoot, func() error {
		if verifyErr := s.verifyPublishImages(ctx, plan.versionID, plan.scene); verifyErr != nil {
			return verifyErr
		}
		return finish()
	})
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return errors.New("发布校验未完成：画面资源正在被其他维护操作占用，请稍后重试")
	}
	return err
}
