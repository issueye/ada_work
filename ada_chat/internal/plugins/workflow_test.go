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
    {"id": "build", "bot": "小B", "task": "跑构建"},
    {"id": "review", "bot": "小C", "task": "看 $.build.result"},
    {"id": "notes", "bot": "小A", "task": "总结"}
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
	if len(ok.Steps) != 3 || ok.Steps[0].Kind != "bot:小B" || ok.Steps[1].Kind != "bot:小C" || ok.Steps[2].Kind != "bot:小A" {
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

// TestWorkflowHostSave 守住面板的写入:新建/覆盖都只落一份定义文件,校验不过就不写,
// 保存后返回的快照要能立刻回读(面板保存完直接刷新,不重新拉一次)。
func TestWorkflowHostSave(t *testing.T) {
	h, ws := scheduleHost(t)

	steps := []json.RawMessage{
		json.RawMessage(`{"id":"build","bot":"小B","task":"跑构建"}`),
		json.RawMessage(`{"id":"notes","bot":"小A","task":"总结"}`),
	}
	info, err := h.workflowSave(WorkflowSaveInput{Name: "nightly", Description: "夜间检查", Steps: steps})
	if err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	if len(info.Workflows) != 1 || info.Workflows[0].Name != "nightly" {
		t.Fatalf("保存后快照应有这条流程: %+v", info.Workflows)
	}
	if info.Workflows[0].Description != "夜间检查" || len(info.Workflows[0].Steps) != 2 {
		t.Fatalf("快照内容不符: %+v", info.Workflows[0])
	}
	// 落盘位置与 agent 的 workflow-helper 一致:换个进程/重启后它还要能跑这条流程。
	path := filepath.Join(ws, workflowDefDir, "nightly.json")
	data, rerr := os.ReadFile(path)
	if rerr != nil {
		t.Fatalf("定义应落盘: %v", rerr)
	}
	var doc struct {
		Workflow string            `json:"workflow"`
		Steps    []json.RawMessage `json:"steps"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("落盘内容不是合法 JSON: %v", err)
	}
	if doc.Workflow != "nightly" || len(doc.Steps) != 2 {
		t.Fatalf("落盘内容不符: %+v", doc)
	}

	// 校验不过的一律不写:名字非法、id 重复、三选一违例。
	if _, err := h.workflowSave(WorkflowSaveInput{Name: "has space", Steps: steps}); err == nil {
		t.Fatal("名字带空格应拒绝")
	}
	if _, err := h.workflowSave(WorkflowSaveInput{Name: "dup", Steps: []json.RawMessage{
		json.RawMessage(`{"id":"a","bot":"小B","task":"一"}`),
		json.RawMessage(`{"id":"a","bot":"小C","task":"二"}`),
	}}); err == nil {
		t.Fatal("重复 id 应拒绝")
	}
	if _, err := h.workflowSave(WorkflowSaveInput{Name: "nobot", Steps: []json.RawMessage{
		json.RawMessage(`{"id":"a","task":"没写派给谁"}`),
	}}); err == nil {
		t.Fatal("缺 bot 应拒绝")
	}
	if _, err := h.workflowSave(WorkflowSaveInput{Name: "notask", Steps: []json.RawMessage{
		json.RawMessage(`{"id":"a","bot":"小B"}`),
	}}); err == nil {
		t.Fatal("缺 task 应拒绝")
	}

	// 删除:文件消失,快照回到空列表。
	if _, err := h.workflowDelete("nightly"); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("删除后文件应不存在: %v", err)
	}
	after := h.workflowInfo()
	if len(after.Workflows) != 0 {
		t.Fatalf("删除后应没有定义: %+v", after.Workflows)
	}
}
