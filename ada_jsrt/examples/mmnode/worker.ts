// mmnode 服务模式的示例:被父进程按 IPC 帧调用,也可以回调父侧能力。
//
// 父进程用 mmnode.Spawn / mmnode.Serve 起它(ServeOptions.HostMethods 决定子能调父哪些方法):
//   go run ./cmd/mmnode serve examples/mmnode/worker.ts --root examples/mmnode
import { handle, log, ready } from "mmnode:ipc";

export function setup(): void {
  handle("add", async (params: { a: number; b: number }) => {
    const sum = params.a + params.b;
    log("info", "add 完成", { sum });
    return { sum };
  });
  handle("fail", () => {
    throw new Error("示例错误");
  });
  ready();
}