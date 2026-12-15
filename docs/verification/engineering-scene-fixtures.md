# 可重复的 V1 工程样例和静态模板

[生成器](../../internal/scada/engineering_scene_test.go)在测试临时目录重用 [import-metadata](../../schemas/testdata/scene-document-v1-samples.json)，生成三个画面，共用本地合成 PNG 和一组模拟点。固定布局版本 `v1-layout-1`，无随机源。每十个图元组成一组，包含数值文本、管线、仪表外形和图片，首组保留原版导入文本的兼容字段。图层、分组、中文字体和动态文本绑定都存入实际 V1 场景，不依赖外部素材或导入脚本。

| 图元 | 独立点 | UTF-8 字节 | SHA-256（Go 1.23.4，LF） |
| ---: | ---: | ---: | --- |
| 100 | 10 | 23,310 | `b72bccebe9e53bb5bf4585773f81fa6b86e09c798f080acb61b1e853448736ca` |
| 1,000 | 100 | 229,827 | `8548e161aa4fdcf73da789ed85d05149905b8239276995e37e2c1f39aa299f3c` |
| 5,000 | 500 | 1,160,106 | `1f00728f83cd2d2da80b1ab7dc39700db828958052c856b6d7adbe600fbf26e8` |

PNG SHA-256：`8f9aae64d410eb9a9ba7a115fec22c431cf937a2a5ca6010dfbca344f8e2dfff`。先确认版本和资源摘要相同，再对比耗时。耗时只覆盖 SaveDraft，不含打开浏览器、选区操作或发布绘制。

```sh
go test -count=3 -v ./internal/scada -run '^TestEngineeringScene'
go test -count=1 ./internal/templates
cd web && npx vitest run tests/reusableTemplates.test.mjs
```

- 三种规模均逐字节校验草稿和发布内容，并检查绑定索引及旧版本并发保存被拒。静态装饰存在未绑定警告，确认前逐项核对只包含该类警告。
- 非法版本、悬空父节点、缺失图片分别拒绝保存，旧草稿不变。保存后再归档绑定点，未确认的发布必须被阻止，且警告指向正确对象和点。归档是可确认警告，不是永久禁止发布。
- 模板前后端都覆盖 50/51 边界。跨画面插入两次，100 个新 ID 必须唯一；只改第一份的位置、尺寸、样式和绑定，再改模板原件，分别检查其他副本和来源。51 个图元在分配 ID 前被拒。静态 V1 模板没有与旧实例的持久链接。

这些是服务层往返和前端模型测试，不等同于把 5,000 图元实测为流畅编辑，也不证明模板参数化或任意厂商原图兼容性。
