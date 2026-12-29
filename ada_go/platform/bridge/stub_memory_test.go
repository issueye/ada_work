package bridge_test

// 测试用的「易变注入」替身:记忆召回已改为宿主能力(见 memory.Store + host.memory.*),
// 但「易变注入必须排在历史对话之后」这条缓存约定仍要有一条不依赖宿主的用例。
// 这里用一个小 TS 插件注入固定段落,只用于位置断言。

import (
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"os"
	"path/filepath"
	"testing"
)

const stubMemoryMark = "【长期记忆】"

// mountStubMemory 挂一个最小插件:在 llm/request 末尾注入固定记忆段。
func mountStubMemory(t *testing.T, app *kernaltest.App) {
	t.Helper()
	dir := t.TempDir()
	manifest := `{
  "id": "stub-memory",
  "name": "stub memory",
  "version": "0.1.0",
  "kind": "ts",
  "entry": "plugin.ts",
  "inject": {"required": ["prompts"]},
  "host": ["prompt"],
  "events": {"waterfall": ["llm/request"]}
}`
	source := `import { appendSystemSection } from "ada:prompt"
export function apply(ctx: any): void {
  ctx.waterfall("llm/request", (req: any, next: (v: any) => any) => {
    const out = next(req)
    const base = out !== null && typeof out === "object" ? out : req
    const messages = Array.isArray(base.messages) ? base.messages : null
    if (messages === null) return out
    appendSystemSection(messages, "` + stubMemoryMark + `", "` + stubMemoryMark + ` 用户偏好中文回答。")
    return out
  }, 120)
}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.ts"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	// ada:prompt 需要 prompts 服务;没有它插件会停在 pending。
	mountBuiltinReadyOK(t, app, "seam-prompts", nil)
	mountInto(t, app, dir, map[string]any{})
}
