// 构建期依赖打包示例:第三方依赖在 package.json 的 dependencies 里声明、
// 安装到 node_modules,mmnode 构建时用 esbuild bundle 进产物并锁定版本与
// 内容 digest(Artifact.Deps);运行时没有 node_modules、也没有裸导入解析。
//
//   go run ./cmd/mmnode run plugin.ts --root examples/mmnode/deps
//   go run ./cmd/mmnode build plugin.ts --root examples/mmnode/deps \
//     -o /tmp/deps.artifact.json   # build 恒为插件形态,产物可直接当 artifact
import { greet } from "tiny-greet";

export function apply(ctx: any): void {
  ctx.tool(
    {
      name: "greet",
      summary: "用打包进产物的第三方依赖打招呼",
      input: {
        type: "object",
        properties: { name: { type: "string" } },
        required: ["name"],
      },
    },
    (args: { name: string }) => greet(args.name),
  );
  console.log(greet("mmnode"));
}
