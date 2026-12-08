# mmnode 示例

这些 `.ts` 是**同一份 TS 脚本规范**的两个形态，直接用 `go run ./cmd/mmnode` 跑，
不需要 Node、不需要 node_modules。

| 文件 | 形态 | 命令 |
|---|---|---|
| `hello.ts` | 程序(`main(ctx, argv)`) | `go run ./cmd/mmnode run examples/mmnode/hello.ts -- a b` |
| `worker.ts` | 服务(`setup()` + `mmnode:ipc`) | `go run ./cmd/mmnode serve examples/mmnode/worker.ts --root examples/mmnode` |

规范体检(不执行):`go run ./cmd/mmnode check examples/mmnode/hello.ts`

产物当插件 artifact:`go run ./cmd/mmnode build examples/mmnode/hello.ts -o /tmp/hello.artifact.json`
——`worker.ts` 用 `mmnode:ipc`,**不能**当插件产物(插件宿主不注册那些模块,构建会直接报错)。

CI 里跑的是 `check`(见仓库根 `.github/workflows/libs.yml`),这样示例不会悄悄写坏。