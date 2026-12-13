import { test } from 'vitest'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { buildSceneModel } from '../src/shared/scene/model/sceneModel'

const fixtures = JSON.parse(readFileSync(new URL('../../schemas/testdata/scene-document-v1-samples.json', import.meta.url), 'utf8'))

for (const name of ['legacy-omitted-fields', 'import-metadata']) {
  test(`SceneDocument V1 renders stored fixture ${name} without mutating it`, () => {
    const {scene} = fixtures.find(fixture => fixture.name === name)
    const snapshot = structuredClone(scene)
    const model = buildSceneModel(scene, {}, true)
    assert.equal(model.width, scene.canvas.width)
    assert.equal(model.height, scene.canvas.height)
    assert.equal(model.shapes.length, 1)
    assert.equal(model.shapes[0].id, scene.objects[0].id)
    assert.equal(model.shapes[0].geometry.text, scene.objects[0].geometry.text)
    assert.deepEqual(scene, snapshot)
  })
}
