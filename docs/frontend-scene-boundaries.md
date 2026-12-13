# 场景前端依赖边界

场景数据和画布可被两端复用，页面业务不能通过公用模块绕到另一端：

- 已发布 /view 以 features/runtime 为运行入口，负责令牌、点位状态、动作、弹窗、趋势和导航。它不能依赖组态工作台或管理端 app。
- 组态工作台包含 features/screens 及尚未迁移的 components/editor 与 components/screens；编辑、导入、保存、发布、层级与选择属于这边，不依赖 features/runtime。
- shared/scene/renderer 只接收通用场景模型、资源作用域与视口，更新画布或发出点位/动作描述。令牌处理、跳转、历史请求和编辑交互由各自入口处理。
- main.ts 挂载已发布视图时不能通过静态依赖加载 app/router；管理端保留动态导入，避免 HashHistory 先改写 #token。

在 web 下运行 npm run boundaries 验证直接依赖及经过中间模块的路径。检查使用仓库已有的 TypeScript 与 Vue 解析器，覆盖静态导入、重导出、类型导入和字符串字面量动态导入，不把注释或展示用字符串误当依赖。间接路径支持相对路径、@/ 别名、模块扩展名、目录 index；违规输出指出依赖链。它不分析计算出的导入路径、动态 Vite glob 或打包后的资产，也不替代浏览器令牌回归。首次运行前执行 npm ci。CI 已有相同的脚本调用，不需要新增工作流。
