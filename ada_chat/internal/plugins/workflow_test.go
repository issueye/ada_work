package plugins

// host.workflow.get 的数据路径:面板只画,读工作区里的定义与运行记录都由这里做。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// writeWorkflowFixture 造一个流程定义 + 一份运行记录,布局与 workflow-helper 一致。
func writeWorkflowFixture(t *testing.T, ws string) {
	t.Helper()
	defDir := filepath.Join(ws, workflowDefDir)
	runDir := filepath.Join(ws, filepath.FromSlash(workflowRunDir))
	if err := os.MkdirAll(defDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	def := `{
  "workflow": "release-check",
  "description": "发布前检查",
  "steps": [
    {"id": "build", "tool": "run_shell", "args": {"command": "go build ./..."}},
    {"id": "review", "agent": {"prompt": "$.build.text"}},
    {"id": "notes", "llm": {"prompt": "总结"}}
  ]
}`
	if err := os.WriteFile(filepath.Join(defDir, "release-check.json"), []byte(def), 0o644); err != nil {
		t.Fatal(err)
	}
	// 第二份定义故意写坏:只该让那一行报错,不能拖垮整块面板。
	if err := os.WriteFile(filepath.Join(defDir, "broken.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := map[string]any{
		"runId": "wf-1", "workflow": "release-check", "failed": "review",
		"updatedAt": "2026-12-11T21:30:00Z",
		"completed": []string{"build"}, "skipped": []string{},
	}
	data, _ := json.Marshal(run)
	if err := os.WriteFile(filepath.Join(runDir, "wf-1.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	// 更旧的一条运行记录:面板必须只显示最近一次。
	older := map[string]any{"runId": "wf-0", "workflow": "release-check",
		"updatedAt": "2026-12-11T20:00:00Z", "completed": []string{}, "skipped": []string{}}
	data0, _ := json.Marshal(older)
	if err := os.WriteFile(filepath.Join(runDir, "wf-0.json"), data0, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestWorkflowHostServices 守住面板要显示的三件事:定义清单、每一步的动作类型、
// 每条流程最近一次运行停在哪一步。
func TestWorkflowHostServices(t *testing.T) {
	h, ws := scheduleHost(t)
	writeWorkflowFixture(t, ws)

	info := h.workflowInfo()
	if !info.HasBot {
		t.Fatalf("有会话时应能定位机器人: %+v", info)
	}
	if info.Dir != filepath.Join(ws, workflowDefDir) {
		t.Fatalf("定义目录不符: %q", info.Dir)
	}
	if len(info.Workflows) != 2 {
		t.Fatalf("应列出 2 条定义(含写坏的那条): %+v", info.Workflows)
	}

	var ok, broken *WorkflowDefInfo
	for i := range info.Workflows {
		switch info.Workflows[i].Name {
		case "release-check":
			ok = &info.Workflows[i]
		case "broken":
			broken = &info.Workflows[i]
		}
	}
	if ok == nil || broken == nil {
		t.Fatalf("没有按名字识别出两条定义: %+v", info.Workflows)
	}
	if broken.Error == "" {
		t.Fatalf("写坏的定义应带错误说明: %+v", broken)
	}
	if ok.Error != "" {
		t.Fatalf("好的定义不该有错误: %+v", ok)
	}
	if ok.Description != "发布前检查" {
		t.Fatalf("描述不符: %q", ok.Description)
	}
	if len(ok.Steps) != 3 || ok.Steps[0].Kind != "tool:run_shell" || ok.Steps[1].Kind != "agent" || ok.Steps[2].Kind != "llm" {
		t.Fatalf("步骤动作类型不符: %+v", ok.Steps)
	}
	if ok.Steps[0].ID != "build" || ok.Steps[1].ID != "review" {
		t.Fatalf("步骤 id 不符: %+v", ok.Steps)
	}
	if ok.Run == nil {
		t.Fatal("应挂上最近一次运行")
	}
	if ok.Run.RunID != "wf-1" || ok.Run.Failed != "review" || ok.Run.Completed != 1 {
		t.Fatalf("最近一次运行不符(应取最新的 wf-1): %+v", ok.Run)
	}
}

// TestWorkflowHostWithoutSession 守住「没有会话」时的可读原因,
// 否则面板会画一个空列表,用户看不出是没会话还是没建流程。
func TestWorkflowHostWithoutSession(t *testing.T) {
	h, _ := scheduleHost(t)
	// 清掉会话:面板的数据源是「当前会话所属机器人」,没有会话就没有工作区。
	h.app.Sessions = nil
	h.Publish(h.app)
	info := h.workflowInfo()
	if info.HasBot {
		t.Fatalf("没有会话时不该报有机器人: %+v", info)
	}
	if info.Error == "" {
		t.Fatalf("没有会话时应给出原因: %+v", info)
	}
}
