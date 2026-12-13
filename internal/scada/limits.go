package scada

import "fmt"

// Runtime capacity contract.
//
// These limits are the single source of truth for what a published screen may
// ask the runtime to load. They are shared by the publish path (this package)
// and by the runtime values/stream endpoints (internal/transport), so a scene
// can never be published successfully and then fail with TOO_MANY_BINDINGS or
// be dropped by the runtime renderer.
//
// The long-term requirement still targets 100000 objects per screen. Reaching
// that needs a sharded/visible-area renderer and a runtime binding quota
// design (authorized shards) agreed with the requester; it must not be achieved
// by silently raising the runtime limits or making the runtime fail after a
// successful publish. Until then a scene above these limits stays editable and
// saveable as a draft (MaxSceneObjects) but is rejected at publish time with an
// operator-facing error, leaving the previous published version untouched.
const (
	// MaxPublishedSceneObjects is the largest object count the runtime scene
	// page may receive. web/src/features/runtime/Runtime.vue enforces the same
	// boundary when it loads a published scene.
	MaxPublishedSceneObjects = 10000
	// MaxRuntimeBindings is the largest number of distinct point bindings the
	// runtime values and runtime stream endpoints serve for one published
	// version (action-only bindings do not consume values).
	MaxRuntimeBindings = 1000
	// MaxSceneObjects is the structural import/save cap, kept above the runtime
	// publish limits so an oversized scene can still be inspected and fixed.
	MaxSceneObjects = 100000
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
