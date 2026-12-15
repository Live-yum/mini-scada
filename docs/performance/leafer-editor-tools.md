# 编辑器临时绘制：同一个 Leafer 视口

## 为什么改

原套索每个有效移动点都会拷贝此前整条路径、遍历响应式坐标并重新生成 SVG 点串。矩形、折线、组件的放置预览和管线拐向还维护一棵独立的 SVG 树。现在，实际绘制仍由原编辑视口负责：

- [工具层](../../web/src/features/screens/editor/editorToolLayer.ts)仅在有内容时挂一个不命中的 [Group](https://github.com/leaferjs/docs/blob/293794792f64331967e6406d61bf27af851b05c0/en/reference/display/Group.md)，复用现有世界坐标、缩放与分片光栅。工具销毁只清理自己持有的节点，切换工具后迟到的卸载不能清空新预览。不把节点写到文档、选中对象索引、保存请求或撤销栈。DOM 保留键盘、拖放、焦点和无障碍语义。
- 套索保留选择判定所需的原始坐标，按移动增量追加 [Line 的扁平坐标](https://github.com/leaferjs/docs/blob/293794792f64331967e6406d61bf27af851b05c0/en/reference/display/Line.md)，只对现有线调用 [forceUpdate('points')](https://github.com/leaferjs/docs/blob/293794792f64331967e6406d61bf27af851b05c0/en/reference/UI/forceUpdate.md)。没有简化选择多边形。几何栅格化仍随路径长度增长。
- 悬停平移复用同一组图元，改变尺寸时才更新预览形状；落点与最终提交仍用既有放置算法。框选和管线沿用工具层，端口、拐向、取消、撤销与只读规则不变。
- 管道属性面板是独立的临时示例，不读实际点。[Leafer Canvas](../../web/src/features/screens/editor/bindings/PipeFlowSample.vue)只在打开及路径、颜色变化时绘制 12 个相位和一个回绕帧。速度和方向由原有流动模型控制 CSS 步进，不开新的 JS 动画循环；无效速度、页面隐藏和减少动态效果时停动。最多 448 × 1,144 个像素（单份 RGBA 约 1.96 MiB，不是进程或 GPU 总占用），关闭时销毁。不用于运行画面，也不把辅助色写回工程。

## 本地六对合成套索回放

Linux amd64、Chromium 160.0.8195.19、DPR 1、1440 × 900，Leafer UI 2.3.5，同一锁文件。[回放用例](../../web/e2e/specs/editor-tool-sequence.spec.ts)每次在隔离服务创建一张 640 × 480 空白图纸，100% 缩放。以虚拟指针按下，再分 256 批派发 2,048 个移动事件，每次允许 Vue 微任务刷新。记录每批处理耗时和相邻 rAF 时间戳间隔。以 A/B、B/A 交替六轮，每臂每项共 1,536 个样本，以下为最近秩，单位 ms。

|版本|指标|中位|P95|P99|最大|超过 25 ms 次数|末四分之一路径 P95|
|---|---|---:|---:|---:|---:|---:|---:|
|svg-reference|8 个事件处理|9.4|19.9|29.7|212.3|31|25.8|
|svg-reference|帧回调间隔|16.7|16.8|33.4|216.6|54|33.3|
|leafer|8 个事件处理|0.2|0.6|2.2|20.0|0|0.6|
|leafer|帧回调间隔|16.7|16.8|16.8|66.6|15|16.8|

每轮事件处理 P95：原版 15.8 / 17.2 / 25.8 / 16.8 / 17.6 / 22.9，新版本 0.7 / 0.5 / 0.4 / 0.5 / 0.8 / 0.6。相邻回调的总体 P95 未变；不能把处理耗时的下降当成帧率同比提升。原版仍需观察到 2,049 个 SVG 顶点；新版本无套索 SVG。两臂均要求主画面只有一个 Canvas，合成后截图变化，取消后恢复原像素，撤销不可用且草稿不变。另用真实浏览器检查拖绘、边界内外像素、Shift 拐向、端口、回退、框选和选择结果。

首轮对照使用 #71 前端和加入工具层的候选版本（管道属性面板独立改动前），只测套索，不把这组数字推广到属性预览、超大工程、触摸设备、采集延迟或其他宿主。对照二进制 SHA-256 为 `7e96be20783bce0484f1a6dbe4eb4805847fbfc2f07be7b0a7724a7af4f4bbd5` 与 `d0a25fd724220644de625c86f81bebdc18806d8948997fb23cef7167d3fe6169`，探针为 `68e576da21edc871ab1647adf717c9c6804f025a4b12f77a53bcdee6ceb0d46c`。每个二进制均先构建嵌入前端；旧版没有此探针，由新版 Playwright 调起旧服务。

```sh
# 在 web 目录，用两个检出的本地合成测试构建。不要传现场服务或现场数据目录。
set -eu
for i in 1 2 3 4 5 6; do
  order='svg-reference leafer'
  if [ "$((i % 2))" = 0 ]; then order='leafer svg-reference'; fi
  for arm in $order; do
    if [ "$arm" = leafer ]; then binary="$NEW_SERVER"; else binary="$OLD_SERVER"; fi
    SCADA_LASSO_TRIAL="$arm" SCADA_VERIFICATION_BINARY="$binary" \
      npm run e2e -- --project=chromium e2e/specs/editor-tool-sequence.spec.ts
  done
done
```

回退时按一个工具层工作包还原视口调用、组件和对应的浏览器断言。无数据库或图纸格式迁移，不改变正式场景上限。
