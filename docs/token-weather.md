# token-weather — 输入框右侧 Token 用量天气插件

把「上下文 Token 用量」显示成一个天气词，挂在输入框上方浮动区的右端。

## 槽位

- `composer.above.right`（`ada_chat` 输入框上方浮动区的右端，`order: 10`）
- 组件：`TokenWeather`，能力：`host.usage.get`

## 天气规则

按 `contextUsed / contextWindow` 的百分比取天气：

| 用量 | 天气 |
|---|---|
| < 30% | 晴天 |
| 30% – 40% | 多云 |
| 40% – 60% | 阴天 |
| 60% – 80% | 小雨 |
| ≥ 80% | 大雨 |

边界是左闭右开：`p < 30 → 晴天`，`p < 40 → 多云`，`p < 60 → 阴天`，`p < 80 → 小雨`，其余 `大雨`。
百分比四舍五入并夹在 0–100；`contextWindow` 为 0 时按 0% 显示。

## 数据

- 首帧：`ctx.api.call('host', 'usage.get')` 取 `UsageInfo`（`contextUsed` / `contextWindow` / `active`）
- 更新：宿主每次用量键变化广播 `usage` 事件，`ctx.on('usage', apply)` 重算
- `active=false`（没有可读用量）时整卡不渲染，不占位

## 文件

- `plugin.json` — 清单（`kind: ui`，`ui.dir: ui`，`ui.capabilities: [host.usage.get]`，`ui.digest`）
- `ui/TokenWeather.tsx` — 受限 TSX 源码
- `ui/TokenWeather.module.js` / `ui/TokenWeather.plan.json` / `ui/ui.manifest.json` — 预编译产物

## 验证

```powershell
cd ada_t
go run ./cmd/adat lint  ../dist/ada-0.3.0-windows-amd64/data/plugins/token-weather/ui -entry TokenWeather
go run ./cmd/adat plugin build  ../dist/ada-0.3.0-windows-amd64/data/plugins/token-weather -write
go run ./cmd/adat plugin verify ../dist/ada-0.3.0-windows-amd64/data/plugins/token-weather/ui
```

## 部署位置

- 发布包安装根：`dist/ada-0.3.0-windows-amd64/data/plugins/token-weather/`
  （`ada_chat` 的 `pluginRoots()` 含 `<exe>/../data/plugins`）
- 源码树：`ada_go/plugins/ui/token-weather/`（下一次 `package.ps1` 打包时会被自动发现）

## 生效方式

`ada_chat` 只在启动时 `LoadRoots`，改完要**重启 ada_chat**（托盘退出后重新运行
`bin/ada_chat.exe`）才装配。开发模式没有 `data/plugins/index.json` 时信任策略放行，
清单里的 `ui.digest` 与产物一致即可装载。

## 已知边界

- 只读展示，不写任何文件、不发网络请求；
- 「输入框右边」没有严格命名的槽位，用的是浮在输入框上方右端的 `composer.above.right`；
  宿主没有提供 `composer.right` 内联槽位，要贴输入框内侧只能改 `ada_chat` 源码加槽位并重编；
- `ctx.api.call` 未声明能力会抛异常——已声明 `host.usage.get`。
