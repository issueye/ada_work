// mmnode 程序模式的最小示例:main(ctx, argv) + console + 退出码。
//
//   go run ./cmd/mmnode run examples/mmnode/hello.ts -- alpha beta
export async function main(_ctx: unknown, argv: string[]): Promise<number> {
  console.log("参数:", argv.join(" "));
  await new Promise((resolve) => setTimeout(resolve, 10));
  console.log("完成");
  return argv.includes("--fail") ? 2 : 0;
}