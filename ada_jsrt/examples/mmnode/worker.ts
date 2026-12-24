// mmnode 服务模式的示例:被父进程按 IPC 帧调用,也可以回调父侧能力。
//
// 父进程用 mmnode.Spawn / mmnode.Serve 起它(ServeOptions.HostMethods 决定子能调父哪些方法):
//   go run ./cmd/mmnode serve examples/mmnode/worker.ts --root examples/mmnode
// 流式 handler(count)用 ctx.emit 发进度块,父侧用 Worker.CallStream 消费;
// 父侧是旧对端(普通 Call)时增量被丢弃,只拿最终结果,所以返回值必须自包含。
import { handle, log, ready } from "mmnode:ipc";

export function setup(): void {
  handle("add", async (params: { a: number; b: number }) => {
    const sum = params.a + params.b;
    log("info", "add 完成", { sum });
    return { sum };
  });
  handle("count", async (params: { n: number }, ctx: any) => {
    for (let i = 1; i <= params.n; i++) {
      // await emit 受背压:父侧消费慢,这里就停住,不无限缓冲。
      await ctx.emit({ progress: i, total: params.n });
    }
    return { total: params.n };
  });
  handle("fail", () => {
    throw new Error("示例错误");
  });
  ready();
}
