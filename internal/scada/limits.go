package scada

import "fmt"

// Runtime capacity contract.
//
// These limits are the single source of truth for what a published screen may
// ask the runtime to load. They are shared by the publish path (this package)
// and by the runtime values/stream endpoints (internal/transport), so a scene
// can never be published successfully and then fail with TOO_MANY_BINDINGS or
// be dropped by the runtime renderer.
const (
	// MaxPublishedSceneObjects is the largest object count the runtime scene
	// page may receive. web/src/features/runtime/Runtime.vue enforces the same
	// boundary when it loads a published scene.
	MaxPublishedSceneObjects = MaxSceneObjects
	// MaxRuntimeBindings is the largest number of distinct point bindings the
	// runtime values and runtime stream endpoints serve for one published
	// version (action-only bindings do not consume values).
	MaxRuntimeBindings = 20_000
	// MaxSceneObjects bounds the number of objects in a saved or published scene.
	MaxSceneObjects = 100_000
	// MaxSceneBytes bounds persisted JSON independently of object count.
	MaxSceneBytes = 32 << 20
	// MaxDraftRequestBytes makes room for the versioned JSON envelope.
	MaxDraftRequestBytes = MaxSceneBytes + (64 << 10)
)

// validateRuntimeCapacity is the D09 publish-time capacity gate: a scene that
// exceeds the runtime object or distinct-binding limits is rejected before the
// published pointer switch, so the previous published version and its tokens
// remain untouched instead of publishing a screen the runtime cannot serve.
func validateRuntimeCapacity(scene *Scene) error {
	if len(scene.Objects) > MaxPublishedSceneObjects {
		return fmt.Errorf("发布拒绝：图元数量 %d 超过运行态上限 %d；请拆分画面或减少图元后再发布", len(scene.Objects), MaxPublishedSceneObjects)
	}
	bindings := make(map[string]struct{})
	for _, object := range scene.Objects {
		for _, binding := range object.Bindings {
			for _, pointID := range binding.PointIDs {
				bindings[pointID] = struct{}{}
			}
		}
	}
	if len(bindings) > MaxRuntimeBindings {
		return fmt.Errorf("发布拒绝：绑定点位数 %d 超过运行态上限 %d；请拆分画面或减少绑定后再发布", len(bindings), MaxRuntimeBindings)
	}
	return nil
}
