# @ada/sdk — TS 插件类型契约

这是 `ada_go` 的 TS 插件**类型声明包**（纯 `.d.ts`，没有运行时代码）：`apply(ctx, config)` 的
`ctx`、`ToolSpec` / `ToolResult`、`ctx.waterfall` 的选项（含 `mode` / `timeoutMs`）以及
`ada:*` 注入模块的类型都在这里。

## 用法

```ts
import type { PluginContext, ToolSpec } from "@ada/sdk"

const spec: ToolSpec = { name: "echo", summary: "回显", input: { type: "object" } }

export function apply(ctx: PluginContext, config: { prefix?: string }) {
  ctx.tool(spec, (args) => (config.prefix || "") + String(args?.text ?? ""))
  ctx.waterfall("llm/request", (req, next) => next(req), {
    priority: 100,
    mode: "mandatory", // 缺省;策略/门禁绝不能改成 best-effort
  })
}
```

在作者自己的 `tsconfig.json` 里加路径映射（不需要装 npm 包）：

```json
{
  "compilerOptions": {
    "target": "ES2022",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "noEmit": true,
    "skipLibCheck": true,
    "types": [],
    "lib": ["ES2022", "DOM"],
    "baseUrl": ".",
    "paths": { "@ada/sdk": ["path/to/ada_go/sdk/ts/index.d.ts"] }
  },
  "include": ["plugin.ts", "path/to/ada_go/sdk/ts/**/*.d.ts"]
}
```

`index.d.ts` 会通过 triple-slash reference 带入 `modules.d.ts`（`ada:fs` / `ada:llm` / …）和
`shims.d.ts`（最小 `node:*` 声明）；这些只是类型，运行期仍由 `ada_jsrt` / `platform/bridge` 注入。

## 仓库内 typecheck

`ada_go/tsconfig.plugins.json` 会检查 `plugins/**/*.ts`、SDK 声明和 `sdk/ts/example/minimal.ts`：

```powershell
# 在 ada_go 目录
pwsh scripts/typecheck-ts.ps1
# 或直接:
npx --yes -p typescript@5.6.3 tsc -p tsconfig.plugins.json
```

Typecheck 是**开发期可选的**检查：构建和运行不需要 Node；esbuild 只做 TS→JS 降级，不做类型检查。
`strict` 暂时关闭（历史插件大量使用 `any`），先保证 SDK/模块签名与常见笔误能被发现；后续可以逐插件收紧。

## 约束

- 类型是契约：改动 `platform/bridge` 的 JS 包装或 `ada_jsrt` 的 Host 方法时，同步改这里，并跑上面的 typecheck。
- 类型不代表权限：`ctx.waterfall` 的 `mode` 由 `platform/bridge` 执行；`best-effort` 只用于提示词增强类改写。
- 配置 schema 放各插件的 `config.schema.json`（kernel 在挂载前用 `kernel/schema` 校验并补默认值），
  类型由作者在 `PluginApply<Config>` 里声明即可；schema 目前不自动生成 d.ts。
