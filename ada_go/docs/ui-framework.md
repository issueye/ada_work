# ui-framework.md — Ada UI：无 Node 的插件化 SPA 前端框架

> 状态：**提案（RFC）**，尚未落地。评审通过后按 §16 的 U0–U3 推进；清单扩展需同步主设计 §9，能力点需同步 §13 与 `caps.md`。
>
> **路线变更（2026-11-28）**：桌面先走 native（`ada_t` + `ui` 段 + 预编译产物），
> 见 [ADR 0019](adr/0019-ui-plugin-integration.md) 与 [ui-plugin-integration.md](ui-plugin-integration.md)；
> 本文的浏览器 SPA 路线**延后**，U0–U3 暂缓，不再作为当前验收口径。
>
> **组件格式变更（2026-12-20）**：本文是浏览器 SPA 的历史 RFC，下文 `.aui` 模板（含 `<template>`/`<style scoped>`）
> 与 `{{ expr }}` 仅作为当时的提案记录保留。native 运行时曾为 `ada_t` 受限 `.tsx`（路线 A），
> 2026-12-28 前端插件 mygo-tsx 重构批4 已整删该旧层，现行运行时是 `ada_tsx` 真 TSX；
> 作者请以 plugin-helper 技能的 tsx/ui-plugin 参考为准。
>
> 关联：[plugin-kernel-design.md](plugin-kernel-design.md)（§2 原则、§9 清单、§13 安全、§14 宿主）、[host-server.md](host-server.md)、[host-desktop.md](host-desktop.md)、[install.md](install.md)、[caps.md](caps.md)、[seam-approval.md](seam-approval.md)、[ADR 0005](adr/0005-ui-infrastructure.md)、[ADR 0006](adr/0006-custom-ui-components.md)、[ADR 0007](adr/0007-host-web-budget.md)、[ADR 0008](adr/0008-desktop-webview-shell.md)、AGENTS.md。

## 0. 结论摘要

**一句话**：用 Go 编译组件/组件包，浏览器只装不编；SPA 由插件拼出来，插件可在运行时从远程装入，风险被签名与信任等级挡住。

| # | 决策 | 替代方案 | 理由 |
|---|---|---|---|
| D1 | **模板与组件在 Go 里编译**，浏览器不做编译 | Vue/Svelte 的 Node 构建；浏览器内运行时编译 | 无 Node；无 `eval`/`new Function`；产物可 golden、可签名、可复现 |
| D2 | 编译产物是**可序列化的 RenderPlan（JSON AST）+ ESM 模块 + 作用域 CSS** | 编译成 JS 渲染函数（Svelte 式） | Plan 是数据，Go 可直接生成/审计/缓存；生成 JS 渲染函数需要另一套 JS 编译器，且与无 Node 目标冲突 |
| D3 | 运行时用**细粒度响应式 + Plan 解释器**直接操作 DOM，不做虚拟 DOM | 虚拟 DOM diff；整树重渲染 | 无编译也能精确更新；包体小；性能可预算 |
| D4 | **一项功能 = 一个组件或一个组件包**：单组件是退化情形，多组件包是常态 | `.vue` 模板 + 独立 `.ts` + `.css` + 构建配置；一个插件塞多个功能 | 交付粒度与功能边界一致；无构建配置；评审时能看清「一个功能到底包含什么」 |
| D5 | 资产**同源供给 + Go 验签**，SPA 只消费已验证产物 | 浏览器直接 `import` 远程 URL；每个插件单独打包 | CSP 可收紧到 `'self'`；信任逻辑只写一遍；可审计、可离线 |
| D6 | **同域运行 = 完全可信**；未签名第三方只能声明式页面或隔离 iframe | 在 JS 里做沙箱/能力检查 | 同域 JS 能读 DOM 与 CSRF token，JS 侧门禁是装饰；真边界是信任等级 |
| D7 | 运行时内核（装载/渲染/路由/服务/作用域）**不是插件**；Shell、页面、插槽、主题全是插件 | 把路由/Shell 也插件化 | 内核只懂 UI 机制、不懂产品；避免「没有它起不来」的插件 |
| D8 | **声明式页面优先**，自定义组件只给 `verified` 及以上 | 所有插件自由画 UI | 保留 AGENTS #12 的主路线（插件产数据）；自定义是显式反转，见 [ADR 0006](adr/0006-custom-ui-components.md) |
| D9 | 产品差异只来自 **preset 的 `ui` 段**（shell/home/theme/locale） | 代码里判断产品 | P4；换 preset 即换产品 |
| D10 | 运行时测试用 **Go + moejs + 操作序列适配器（op trace）**，真实 DOM 只做少量浏览器冒烟 | Vitest/Playwright（需要 Node） | 渲染核心输出确定性操作日志，CI 只跑 Go；DOM 适配器同时服务浏览器与测试 |

**不做什么**：SSR/水合、Node 工具链、浏览器内 TS/SFC 编译、任意 npm 生命周期脚本、PWA/Service Worker（U3 之后再议）、iframe 隔离（U2 原型，不阻塞主线）。

---


## 墓碑说明（2026-12-24 文档收敛）

浏览器 SPA 路线已延后，现行路线是 ada_tsx 把真 TSX 前端插件挂到 mygo 原生控件；
ada_t 只剩包层与主题令牌（见 [ada_t/README.md](../../ada_t/README.md)），UI 插件接入见 [ui-plugin-integration.md](ui-plugin-integration.md)，
相关 ADR 0005/0006/0007/0008/0019 保留。原 §1–§17 与附录 A–E 的完整设计（.aui 组件包、
编译管线、运行时、远程加载、安全模型、里程碑）已删除，历史靠 git 追溯；若重启 web 路线，
从 git 历史恢复本文并重新评审，不要按旧稿直接施工。

重启前提：native 路线出现不可接受的缺口、且有明确的 web 宿主需求；届时先更新 ADR 0005。
