package bridge_test

import (
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/bridge"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_jsrt/jsrt"
)

// TestNodeChildProcess 验证 node:child_process 只有 execFile/execFileSync,
// 且命令经 shell seam 执行(不经过 shell 解析)。
func TestNodeChildProcess(t *testing.T) {
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountBuiltinReadyOK(t, app, "seam-shell", nil)
	mountBuiltinReadyOK(t, app, "shell-local", map[string]any{"workspace": t.TempDir()})

	art := buildArtifact(t, map[string]string{
		"plugin.ts": `import { execFileSync, spawn } from "node:child_process"
type Ctx = { provide: (name: string, value: unknown) => void }
export function apply(ctx: Ctx) {
  const out = execFileSync("go", ["version"], { cwd: "/workspace", timeout: 10000 })
  let spawnError = ""
  try { spawn("go", []) } catch (e) { spawnError = e.code }
  ctx.provide("child.probe", { out, spawnError })
}`,
	})
	p, err := bridge.New(bridge.Options{
		Name: "node-child", Artifact: art, HostAllow: []string{"shell"},
		Inject: contract.Inject{Names: []string{"shell"}},
	})
	kernaltest.NoErr(t, err)
	mountReadyOK(t, app, p, nil)

	data := kernaltest.Service[*jsrt.Service](t, app, "child.probe").Data()
	out, _ := data["out"].(string)
	if !strings.Contains(out, "go version") {
		t.Fatalf("execFileSync 输出不正确: %q", out)
	}
	if data["spawnError"] != "ERR_NOT_SUPPORTED" {
		t.Fatalf("spawn 应显式失败: %+v", data)
	}
}
