# ada_t — 插件包层与主题令牌

> 前端插件 mygo-tsx 重构批4(2026-12-28)删除了本模块的旧渲染层:
> RenderPlan 编译(`internal/tsxc`/`templatec`/`expr`/`stylec`/`compile`)、
> `surface.js` 响应式运行时(`internal/rt`)、四渲染后端(`backend/`
> mygoui/lobe/headless/embed 对账层)、`widget/`、`cmd/adat` 与示例
> 整删不留 shim。前端插件运行时现为 `ada_tsx`(真 TSX,format 3 产物
> 或源码装载);旧 ada_t 模板标记源码/旧清单/format 2 产物由桌面宿主
> 明示拒绝,需按 ada_tsx 作者面重写并重新打包签名。

本模块只保留非 UI 渲染的包层职责:

| 包 | 职责 |
| --- | --- |
| `plugin/` | 插件清单桌面侧读取入口(`plugin.json` 解析/校验转发 `ada_plugin`)、标准槽位常量、安装索引只读视图(`index.json` 信任结论)、签名信封验签(`plugin.sig.json` + keyring + 组合摘要重算) |
| `lobe/` | Lobe 主题令牌(明暗/主色/皮肤的原生令牌与扁平令牌表),桌面宿主与插件主题下发共用一份键集合 |

清单字段与两侧校验器在 `ada_plugin`(并集 struct + ValidateAgent/
ValidateUI,ADR 0027);本模块不声明自己的清单字段。旧清单(无 kind/
顶层 slots/内嵌 sha256·signature)只解析供诊断,宿主装载时拒绝。

验证:`go test ./... && go vet ./...`(本目录)。
