# 第三方依赖许可清单

生成方式：`python scripts/license_report.py`。完整复核用[缓存校验入口](verification/source-inventory.md)，清单项为识别线索，不表示获准分发。这是**源码级**清单：Go 模块（`go list -m all`）与 npm 包（`package-lock.json` / `node_modules`）。IoTDB、转换器等容器镜像、操作系统包与其他运行时不在本清单内，交付 SBOM 需另行覆盖。

生成时间（UTC）：2026-12-15T18:40:16Z

## 汇总

| 来源 | 数量 | 未识别 |
|---|---|---|
| Go 模块 | 77 | 3 |
| npm 包 | 239 | 0 |

许可证分布（合并）：

- MIT：247
- BSD-3-Clause：37
- Apache-2.0：19
- ISC：4
- BSD-2-Clause：3
- 见许可证文件（需人工确认）：3
- 0BSD：1
- EPL-2.0：1
- Unlicense：1

## Go 模块

| 模块 | 版本 | 许可证 |
|---|---|---|
| github.com/apache/iotdb-client-go/v2 | v2.0.8 | Apache-2.0 |
| github.com/apache/thrift | v0.15.0 | 见许可证文件（需人工确认） |
| github.com/bytedance/sonic | v1.11.6 | Apache-2.0 |
| github.com/bytedance/sonic/loader | v0.1.1 | Apache-2.0 |
| github.com/cloudwego/base64x | v0.1.4 | Apache-2.0 |
| github.com/cloudwego/iasm | v0.2.0 | Apache-2.0 |
| github.com/davecgh/go-spew | v1.1.1 | ISC |
| github.com/dustin/go-humanize | v1.0.1 | MIT |
| github.com/eclipse/paho.mqtt.golang | v1.5.0 | EPL-2.0 |
| github.com/gabriel-vasile/mimetype | v1.4.3 | MIT |
| github.com/gin-contrib/sse | v0.1.0 | MIT |
| github.com/gin-gonic/gin | v1.10.0 | MIT |
| github.com/go-playground/assert/v2 | v2.2.0 | MIT |
| github.com/go-playground/locales | v0.14.1 | MIT |
| github.com/go-playground/universal-translator | v0.18.1 | MIT |
| github.com/go-playground/validator/v10 | v10.20.0 | MIT |
| github.com/goburrow/serial | v0.1.0 | MIT |
| github.com/goccy/go-json | v0.10.2 | MIT |
| github.com/golang/mock | v1.5.0 | Apache-2.0 |
| github.com/golang/protobuf | v1.5.0 | BSD-3-Clause |
| github.com/google/go-cmp | v0.5.5 | BSD-3-Clause |
| github.com/google/gofuzz | v1.0.0 | Apache-2.0 |
| github.com/google/pprof | v0.0.0-20240409012703-83162a5b38cd | Apache-2.0 |
| github.com/google/uuid | v1.6.0 | BSD-3-Clause |
| github.com/gopcua/opcua | v0.9.4 | MIT |
| github.com/gorilla/websocket | v1.5.3 | BSD-2-Clause |
| github.com/json-iterator/go | v1.1.12 | MIT |
| github.com/klauspost/cpuid/v2 | v2.2.7 | MIT |
| github.com/knz/go-libedit | v1.10.1 | Apache-2.0 |
| github.com/leodido/go-urn | v1.4.0 | MIT |
| github.com/mattn/go-isatty | v0.0.20 | MIT |
| github.com/modern-go/concurrent | v0.0.0-20180306012644-bacd9c7ef1dd | Apache-2.0 |
| github.com/modern-go/reflect2 | v1.0.2 | Apache-2.0 |
| github.com/mohae/deepcopy | v0.0.0-20170929034955-c48cc78d4826 | MIT |
| github.com/ncruces/go-strftime | v0.1.9 | MIT |
| github.com/pelletier/go-toml/v2 | v2.2.2 | MIT |
| github.com/pmezard/go-difflib | v1.0.0 | 见许可证文件（需人工确认） |
| github.com/remyoudompheng/bigfft | v0.0.0-20230129092748-24d4a6f8daec | BSD-3-Clause |
| github.com/richardlehane/mscfb | v1.0.4 | Apache-2.0 |
| github.com/richardlehane/msoleps | v1.0.4 | Apache-2.0 |
| github.com/simonvetter/modbus | v1.6.4 | MIT |
| github.com/stretchr/objx | v0.5.2 | MIT |
| github.com/stretchr/testify | v1.10.0 | MIT |
| github.com/twitchyliquid64/golang-asm | v0.15.1 | BSD-3-Clause |
| github.com/ugorji/go/codec | v1.2.12 | MIT |
| github.com/xuri/efp | v0.0.0-20240408161823-9ad904a10d6d | BSD-3-Clause |
| github.com/xuri/excelize/v2 | v2.9.0 | BSD-3-Clause |
| github.com/xuri/nfp | v0.0.0-20240318013403-ab9948c2c4a7 | BSD-3-Clause |
| golang.org/x/arch | v0.8.0 | BSD-3-Clause |
| golang.org/x/crypto | v0.31.0 | BSD-3-Clause |
| golang.org/x/exp | v0.0.0-20241204233417-43b7b7cde48d | BSD-3-Clause |
| golang.org/x/image | v0.18.0 | BSD-3-Clause |
| golang.org/x/mod | v0.17.0 | BSD-3-Clause |
| golang.org/x/net | v0.30.0 | BSD-3-Clause |
| golang.org/x/sync | v0.10.0 | BSD-3-Clause |
| golang.org/x/sys | v0.28.0 | BSD-3-Clause |
| golang.org/x/term | v0.27.0 | BSD-3-Clause |
| golang.org/x/text | v0.21.0 | BSD-3-Clause |
| golang.org/x/tools | v0.21.1-0.20240508182429-e35e4ccd0d2d | BSD-3-Clause |
| golang.org/x/xerrors | v0.0.0-20191204190536-9bdfabe68543 | BSD-3-Clause |
| google.golang.org/protobuf | v1.34.1 | BSD-3-Clause |
| gopkg.in/check.v1 | v0.0.0-20161208181325-20d25e280405 | BSD-2-Clause |
| gopkg.in/yaml.v3 | v3.0.1 | 见许可证文件（需人工确认） |
| modernc.org/cc/v4 | v4.21.4 | BSD-3-Clause |
| modernc.org/ccgo/v4 | v4.19.2 | BSD-3-Clause |
| modernc.org/fileutil | v1.3.0 | BSD-3-Clause |
| modernc.org/gc/v2 | v2.4.1 | BSD-3-Clause |
| modernc.org/libc | v1.55.3 | BSD-3-Clause |
| modernc.org/mathutil | v1.6.0 | BSD-3-Clause |
| modernc.org/memory | v1.8.0 | BSD-3-Clause |
| modernc.org/opt | v0.1.3 | BSD-3-Clause |
| modernc.org/sortutil | v1.2.0 | BSD-3-Clause |
| modernc.org/sqlite | v1.34.5 | BSD-3-Clause |
| modernc.org/strutil | v1.2.0 | BSD-3-Clause |
| modernc.org/token | v1.1.0 | BSD-3-Clause |
| nullprogram.com/x/optparse | v1.0.0 | Unlicense |
| rsc.io/pdf | v0.1.1 | BSD-3-Clause |

## npm 包

| 包 | 版本 | 许可证 |
|---|---|---|
| @babel/helper-string-parser | 7.29.17 | MIT |
| @babel/helper-validator-identifier | 7.29.17 | MIT |
| @babel/parser | 7.29.17 | MIT |
| @babel/types | 7.29.17 | MIT |
| @codemirror/autocomplete | 6.20.4 | MIT |
| @codemirror/commands | 6.11.2 | MIT |
| @codemirror/lang-javascript | 6.2.5 | MIT |
| @codemirror/language | 6.13.1 | MIT |
| @codemirror/lint | 6.9.8 | MIT |
| @codemirror/search | 6.7.3 | MIT |
| @codemirror/state | 6.7.6 | MIT |
| @codemirror/streamparser | 6.0.0 | MIT |
| @codemirror/view | 6.44.3 | MIT |
| @ctrl/tinycolor | 3.6.1 | MIT |
| @element-plus/icons-vue | 2.3.2 | MIT |
| @esbuild/aix-ppc64 | 0.24.2 | MIT |
| @esbuild/android-arm | 0.24.2 | MIT |
| @esbuild/android-arm64 | 0.24.2 | MIT |
| @esbuild/android-x64 | 0.24.2 | MIT |
| @esbuild/darwin-arm64 | 0.24.2 | MIT |
| @esbuild/darwin-x64 | 0.24.2 | MIT |
| @esbuild/freebsd-arm64 | 0.24.2 | MIT |
| @esbuild/freebsd-x64 | 0.24.2 | MIT |
| @esbuild/linux-arm | 0.24.2 | MIT |
| @esbuild/linux-arm64 | 0.24.2 | MIT |
| @esbuild/linux-ia32 | 0.24.2 | MIT |
| @esbuild/linux-loong64 | 0.24.2 | MIT |
| @esbuild/linux-mips64el | 0.24.2 | MIT |
| @esbuild/linux-ppc64 | 0.24.2 | MIT |
| @esbuild/linux-riscv64 | 0.24.2 | MIT |
| @esbuild/linux-s390x | 0.24.2 | MIT |
| @esbuild/linux-x64 | 0.24.2 | MIT |
| @esbuild/netbsd-arm64 | 0.24.2 | MIT |
| @esbuild/netbsd-x64 | 0.24.2 | MIT |
| @esbuild/openbsd-arm64 | 0.24.2 | MIT |
| @esbuild/openbsd-x64 | 0.24.2 | MIT |
| @esbuild/sunos-x64 | 0.24.2 | MIT |
| @esbuild/win32-arm64 | 0.24.2 | MIT |
| @esbuild/win32-ia32 | 0.24.2 | MIT |
| @esbuild/win32-x64 | 0.24.2 | MIT |
| @floating-ui/core | 1.8.0 | MIT |
| @floating-ui/dom | 1.8.0 | MIT |
| @floating-ui/utils | 0.2.12 | MIT |
| @jridgewell/sourcemap-codec | 1.6.0 | MIT |
| @leafer-in/interface | 2.3.5 | MIT |
| @leafer-ui/app | 2.3.5 | MIT |
| @leafer-ui/bounds | 2.3.5 | MIT |
| @leafer-ui/color | 2.3.5 | MIT |
| @leafer-ui/core | 2.3.5 | MIT |
| @leafer-ui/data | 2.3.5 | MIT |
| @leafer-ui/decorator | 2.3.5 | MIT |
| @leafer-ui/display | 2.3.5 | MIT |
| @leafer-ui/display-module | 2.3.5 | MIT |
| @leafer-ui/draw | 2.3.5 | MIT |
| @leafer-ui/effect | 2.3.5 | MIT |
| @leafer-ui/event | 2.3.5 | MIT |
| @leafer-ui/external | 2.3.5 | MIT |
| @leafer-ui/hit | 2.3.5 | MIT |
| @leafer-ui/interaction | 2.3.5 | MIT |
| @leafer-ui/interaction-web | 2.3.5 | MIT |
| @leafer-ui/interface | 2.3.5 | MIT |
| @leafer-ui/paint | 2.3.5 | MIT |
| @leafer-ui/partner | 2.3.5 | MIT |
| @leafer-ui/render | 2.3.5 | MIT |
| @leafer-ui/text | 2.3.5 | MIT |
| @leafer-ui/web | 2.3.5 | MIT |
| @leafer/canvas | 2.3.5 | MIT |
| @leafer/canvas-web | 2.3.5 | MIT |
| @leafer/core | 2.3.5 | MIT |
| @leafer/data | 2.3.5 | MIT |
| @leafer/debug | 2.3.5 | MIT |
| @leafer/decorator | 2.3.5 | MIT |
| @leafer/display | 2.3.5 | MIT |
| @leafer/display-module | 2.3.5 | MIT |
| @leafer/event | 2.3.5 | MIT |
| @leafer/file | 2.3.5 | MIT |
| @leafer/helper | 2.3.5 | MIT |
| @leafer/image | 2.3.5 | MIT |
| @leafer/image-web | 2.3.5 | MIT |
| @leafer/interface | 2.3.5 | MIT |
| @leafer/layout | 2.3.5 | MIT |
| @leafer/layouter | 2.3.5 | MIT |
| @leafer/list | 2.3.5 | MIT |
| @leafer/math | 2.3.5 | MIT |
| @leafer/partner | 2.3.5 | MIT |
| @leafer/path | 2.3.5 | MIT |
| @leafer/platform | 2.3.5 | MIT |
| @leafer/renderer | 2.3.5 | MIT |
| @leafer/selector | 2.3.5 | MIT |
| @leafer/task | 2.3.5 | MIT |
| @leafer/watcher | 2.3.5 | MIT |
| @leafer/web-core | 2.3.5 | MIT |
| @lezer/common | 1.5.7 | MIT |
| @lezer/highlight | 1.2.5 | MIT |
| @lezer/javascript | 1.5.8 | MIT |
| @lezer/lr | 1.4.13 | MIT |
| @marijn/find-cluster-break | 1.0.4 | MIT |
| @playwright/test | 1.66.0 | Apache-2.0 |
| @popperjs/core | 2.11.8 | MIT |
| @rollup/rollup-android-arm-eabi | 4.70.0 | MIT |
| @rollup/rollup-android-arm64 | 4.70.0 | MIT |
| @rollup/rollup-android-x64 | 4.70.0 | MIT |
| @rollup/rollup-darwin-arm64 | 4.70.0 | MIT |
| @rollup/rollup-darwin-x64 | 4.70.0 | MIT |
| @rollup/rollup-freebsd-arm64 | 4.70.0 | MIT |
| @rollup/rollup-freebsd-x64 | 4.70.0 | MIT |
| @rollup/rollup-linux-arm-gnueabihf | 4.70.0 | MIT |
| @rollup/rollup-linux-arm-musleabihf | 4.70.0 | MIT |
| @rollup/rollup-linux-arm64-gnu | 4.70.0 | MIT |
| @rollup/rollup-linux-arm64-musl | 4.70.0 | MIT |
| @rollup/rollup-linux-loong64-gnu | 4.70.0 | MIT |
| @rollup/rollup-linux-loong64-musl | 4.70.0 | MIT |
| @rollup/rollup-linux-ppc64-gnu | 4.70.0 | MIT |
| @rollup/rollup-linux-ppc64-musl | 4.70.0 | MIT |
| @rollup/rollup-linux-riscv64-gnu | 4.70.0 | MIT |
| @rollup/rollup-linux-riscv64-musl | 4.70.0 | MIT |
| @rollup/rollup-linux-s390x-gnu | 4.70.0 | MIT |
| @rollup/rollup-linux-x64-gnu | 4.70.0 | MIT |
| @rollup/rollup-linux-x64-musl | 4.70.0 | MIT |
| @rollup/rollup-openbsd-x64 | 4.70.0 | MIT |
| @rollup/rollup-openharmony-arm64 | 4.70.0 | MIT |
| @rollup/rollup-win32-arm64-msvc | 4.70.0 | MIT |
| @rollup/rollup-win32-ia32-msvc | 4.70.0 | MIT |
| @rollup/rollup-win32-x64-gnu | 4.70.0 | MIT |
| @rollup/rollup-win32-x64-msvc | 4.70.0 | MIT |
| @types/chai | 5.2.3 | MIT |
| @types/deep-eql | 4.0.2 | MIT |
| @types/estree | 1.0.11 | MIT |
| @types/lodash | 4.17.28 | MIT |
| @types/lodash-es | 4.17.12 | MIT |
| @types/web-bluetooth | 0.0.16 | MIT |
| @vitejs/plugin-vue | 5.2.1 | MIT |
| @vitest/expect | 3.2.7 | MIT |
| @vitest/mocker | 3.2.7 | MIT |
| @vitest/mocker/node_modules/estree-walker | 3.0.3 | MIT |
| @vitest/pretty-format | 3.2.7 | MIT |
| @vitest/runner | 3.2.7 | MIT |
| @vitest/snapshot | 3.2.7 | MIT |
| @vitest/spy | 3.2.7 | MIT |
| @vitest/utils | 3.2.7 | MIT |
| @volar/language-core | 2.4.32 | MIT |
| @volar/language-service | 2.4.32 | MIT |
| @volar/source-map | 2.4.32 | MIT |
| @volar/typescript | 2.4.32 | MIT |
| @vue/compiler-core | 3.5.13 | MIT |
| @vue/compiler-dom | 3.5.13 | MIT |
| @vue/compiler-sfc | 3.5.13 | MIT |
| @vue/compiler-ssr | 3.5.13 | MIT |
| @vue/compiler-vue2 | 2.7.16 | MIT |
| @vue/devtools-api | 6.6.4 | MIT |
| @vue/language-core | 2.2.0 | MIT |
| @vue/reactivity | 3.5.13 | MIT |
| @vue/runtime-core | 3.5.13 | MIT |
| @vue/runtime-dom | 3.5.13 | MIT |
| @vue/server-renderer | 3.5.13 | MIT |
| @vue/shared | 3.5.13 | MIT |
| @vueuse/core | 9.13.0 | MIT |
| @vueuse/core/node_modules/vue-demi | 0.14.10 | MIT |
| @vueuse/metadata | 9.13.0 | MIT |
| @vueuse/shared | 9.13.0 | MIT |
| @vueuse/shared/node_modules/vue-demi | 0.14.10 | MIT |
| acorn | 8.19.2 | MIT |
| alien-signals | 0.4.14 | MIT |
| assertion-error | 2.0.1 | MIT |
| async-validator | 4.2.5 | MIT |
| balanced-match | 1.0.2 | MIT |
| brace-expansion | 2.1.8 | MIT |
| cac | 6.7.14 | MIT |
| chai | 5.3.3 | MIT |
| check-error | 2.1.3 | MIT |
| crelt | 1.0.7 | MIT |
| csstype | 3.2.4 | MIT |
| dayjs | 1.11.23 | MIT |
| de-indent | 1.0.2 | MIT |
| debug | 4.4.3 | MIT |
| deep-eql | 5.0.2 | MIT |
| echarts | 5.6.0 | Apache-2.0 |
| element-plus | 2.9.3 | MIT |
| entities | 4.5.0 | BSD-2-Clause |
| es-module-lexer | 1.7.0 | MIT |
| esbuild | 0.24.2 | MIT |
| escape-html | 1.0.3 | MIT |
| estree-walker | 2.0.2 | MIT |
| expect-type | 1.4.0 | Apache-2.0 |
| fdir | 6.5.0 | MIT |
| fsevents | 2.3.3 | MIT |
| he | 1.2.0 | MIT |
| js-tokens | 9.0.1 | MIT |
| leafer-ui | 2.3.5 | MIT |
| lodash | 4.18.1 | MIT |
| lodash-es | 4.18.1 | MIT |
| lodash-unified | 1.0.3 | MIT |
| loupe | 3.2.1 | MIT |
| magic-string | 0.30.21 | MIT |
| memoize-one | 6.0.0 | MIT |
| minimatch | 9.0.9 | ISC |
| ms | 2.1.3 | MIT |
| muggle-string | 0.4.1 | MIT |
| nanoid | 3.3.20 | MIT |
| normalize-wheel-es | 1.2.0 | BSD-3-Clause |
| path-browserify | 1.0.1 | MIT |
| pathe | 2.0.3 | MIT |
| pathval | 2.0.1 | MIT |
| picocolors | 1.1.1 | ISC |
| picomatch | 4.0.7 | MIT |
| pinia | 2.3.0 | MIT |
| pinia/node_modules/vue-demi | 0.14.10 | MIT |
| playwright | 1.66.0 | Apache-2.0 |
| playwright-core | 1.66.0 | Apache-2.0 |
| postcss | 8.5.34 | MIT |
| rollup | 4.70.0 | MIT |
| siginfo | 2.0.0 | ISC |
| source-map-js | 1.3.0 | BSD-3-Clause |
| stackback | 0.0.2 | MIT |
| std-env | 3.10.0 | MIT |
| strip-literal | 3.1.0 | MIT |
| style-mod | 4.1.5 | MIT |
| tinybench | 2.9.0 | MIT |
| tinyexec | 0.3.2 | MIT |
| tinyglobby | 0.2.17 | MIT |
| tinypool | 1.1.1 | MIT |
| tinyrainbow | 2.0.0 | MIT |
| tinyspy | 4.0.6 | MIT |
| tslib | 2.3.0 | 0BSD |
| typescript | 5.7.3 | Apache-2.0 |
| vite | 6.0.7 | MIT |
| vite-node | 3.2.4 | MIT |
| vitest | 3.2.7 | MIT |
| vscode-jsonrpc | 10.0.2 | MIT |
| vscode-languageserver-protocol | 3.18.7 | MIT |
| vscode-languageserver-textdocument | 1.0.16 | MIT |
| vscode-languageserver-types | 3.18.6 | MIT |
| vscode-uri | 3.2.0 | MIT |
| vue | 3.5.13 | MIT |
| vue-router | 4.5.0 | MIT |
| vue-tsc | 2.2.0 | MIT |
| w3c-keyname | 2.2.8 | MIT |
| why-is-node-running | 2.3.0 | MIT |
| zrender | 5.6.1 | BSD-3-Clause |

## 需人工核实

- Go：github.com/apache/thrift v0.15.0（见许可证文件（需人工确认））
- Go：github.com/pmezard/go-difflib v1.0.0（见许可证文件（需人工确认））
- Go：gopkg.in/yaml.v3 v3.0.1（见许可证文件（需人工确认））

## 边界

- 许可证仅按许可证文件/包元数据识别，**不是法律意见**；交付前仍需按分发方式复核义务（NOTICE、源码提供、动态链接等）。
- Go 模块来自完整模块图。缓存缺失仍保留模块并标为未找到；多个证据冲突时需人工确认。NOTICE 不用于推断许可类型，分发时仍须检查其义务。
- 容器镜像（IoTDB、转换器）、系统包、字体与运行时不在此清单。
