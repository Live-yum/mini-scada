# M3：编辑器批量选区与查找

原索引分支在每次查单个对象时也创建集合、中间数组并排序。改为命中单元素数组时直接查表；其他请求按 ID 去重并遍历一次，发现顺序逆转才按文档位置排序。重复 ID、不在当前索引范围的场景仍扫描原始数组。索引只负责拓扑；返回的是现有对象，不复制几何与样式。

[等价性](../../web/tests/editorSceneLookup.test.mjs)以原文档顺序过滤为对照，覆盖 0/1/100/1,000/5,000、倒序、未知 ID、重复请求、数组、集合和只能遍历一次的输入，比较每个引用及其位置。原重复 ID 场景、响应式替换和重建测试保留。

[浏览器用例](../../web/e2e/specs/editor-align-increment.spec.ts)实际保存 5,000 图元，两个可选数量分别为 100 与 1,000。其余在可见、不可选的参照层。逐项检查多选、对齐、单次撤销、指针拖动、单次撤销与重做、重新保存。以首对象实际平移量为基准，逐字段核对整个场景，未选对象必须不变。记录各操作从驱动开始到界面就绪的墙钟时间及阶段末 JS 堆，不是纯脚本耗时、整进程内存或完整工程混合图元测试。

```sh
cd web
npx vitest run tests/editorSceneLookup.test.mjs
node scripts/bench-editor-lookup.mjs
npm run e2e -- --project=chromium --grep '五千图元中批量选中' e2e/specs/editor-align-increment.spec.ts
PLAYWRIGHT_INCLUDE_EDGE=1 npm run e2e -- --project=edge --grep '五千图元中批量选中' e2e/specs/editor-align-increment.spec.ts
```

微基准固定预建索引、对象与 Node 进程。旧路径复现集合、flatMap 与排序；候选调用生产导出。每档预热四对，再交替十三对。输出包含每轮调用数、每轮每次平均纳秒与轮次中位。隔离查找不代表整次编辑提速；浏览器行为失败或倒退时，不以微基准代替回归。
