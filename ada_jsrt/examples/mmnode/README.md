# mmnode 示例

这些 `.ts` 是**同一份 TS 脚本规范**的形态，直接用 `go run ./cmd/mmnode` 跑，
不需要 Node。`deps/` 示例带一份 vendored 的 `node_modules`：第三方依赖在
构建期打包进产物，运行时不读它（见下）。

| 文件 | 形态 | 命令 |
|---|---|---|
| `hello.ts` | 程序(`main(ctx, argv)`) | `go run ./cmd/mmnode run examples/mmnode/hello.ts -- a b` |
| `worker.ts` | 服务(`setup()` + `mmnode:ipc`) | `go run ./cmd/mmnode serve examples/mmnode/worker.ts --root examples/mmnode` |
| `deps/plugin.ts` | 插件(`apply(ctx)` + 第三方依赖) | `go run ./cmd/mmnode run plugin.ts --root examples/mmnode/deps` |

规范体检(不执行):`go run ./cmd/mmnode check examples/mmnode/hello.ts`

产物当插件 artifact:`go run ./cmd/mmnode build examples/mmnode/hello.ts -o /tmp/hello.artifact.json`
——`worker.ts` 用 `mmnode:ipc`,**不能**当插件产物(插件宿主不注册那些模块,构建会直接报错)。

`deps/` 是构建期依赖打包的示例:`deps/package.json` 的 `dependencies` 声明
`tiny-greet`,它已装在 `deps/node_modules/`(示例里 vendored 一份,免联网;
真实项目由包管理器安装)。构建时 esbuild 把它 bundle 进产物并把实际版本与
内容 digest 锁进 `Artifact.Deps`;未声明的依赖、版本不符、`.node` 原生模块
一律拒绝。产物自包含:`go run ./cmd/mmnode build plugin.ts --root examples/mmnode/deps -o /tmp/deps.artifact.json`
之后删掉 `node_modules` 产物仍可运行。

CI 里跑的是 `check`(见仓库根 `.github/workflows/libs.yml`),这样示例不会悄悄写坏。