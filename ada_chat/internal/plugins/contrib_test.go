package plugins

// 批 3 UI 插件通道回归:host.report.section 归集到当前会话
// 生成中的机器人轮次、host.preamble.register/set 声明先行、
// 未装载冒充拒绝、卸载回收 preamble 登记。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

func writeContribPlugin(t *testing.T, root string) string {
	t.Helper()
	dir := filepath.Join(root, "contrib-demo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{
  "id": "contrib-demo", "name": "贡献示例", "version": "0.1.0", "kind": "ui", "caps": ["ui"],
  "ui": {"apiVersion": 1, "dir": ".", "entry": "ContribEntry", "components": ["ContribEntry"],
         "slots": [{"slot": "sidebar.item", "component": "ContribEntry", "title": "贡献"}],
         "capabilities": ["host.report.section", "host.preamble.register", "host.preamble.set"]}
}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	tsx := `export default {
  name: 'ContribEntry',
  setup(props, ctx) { return { theme: ctx.theme() } },
}
export const template = (<Text>贡献占位</Text>)
`
	if err := os.WriteFile(filepath.Join(dir, "ContribEntry.tsx"), []byte(tsx), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestContribHostServices(t *testing.T) {
	a, h := commandHost(t)
	// 当前会话一轮生成中的机器人轮次。
	s := a.Sessions[0]
	m := &app.Message{ID: 42, Role: app.RoleAssistant, Streaming: true, ExecMode: app.ExecModeRobot}
	s.Messages = append(s.Messages, m)
	dir := writeContribPlugin(t, t.TempDir())
	if _, err := h.LoadDir(dir); err != nil {
		t.Fatalf("装载贡献插件(能力声明应被宿主暴露面接受): %v", err)
	}
	// 暴露面含三服务(consent 声明拼错时 checkCapabilities 据此拒)。
	exposed := map[string]bool{}
	for _, c := range h.adat.HostCapabilities() {
		exposed[c] = true
	}
	for _, svc := range contribHostServices {
		if !exposed[svc] {
			t.Errorf("宿主应暴露 %s", svc)
		}
	}

	res, err := h.reportSection(ReportSectionInput{
		PluginID: "contrib-demo", Title: "导出明细", Lines: []string{"共 3 个文件"},
	})
	if err != nil || !res.Recorded || res.Turn != m.ID {
		t.Fatalf("report.section 应归集本轮: %+v err=%v", res, err)
	}
	if _, err := h.reportSection(ReportSectionInput{
		PluginID: "ghost", Title: "冒充", Lines: []string{"x"},
	}); err == nil {
		t.Fatal("未装载插件提交汇报段应拒绝")
	}
	if _, err := h.reportSection(ReportSectionInput{
		PluginID: "contrib-demo", Title: "契约核对", Lines: []string{"全部完成"},
	}); err == nil {
		t.Fatal("保留标题应拒绝")
	}

	// preamble:未注册先 set 拒绝;注册+set 后下一轮注入;卸载回收。
	if _, err := h.preambleSet(PreambleSetInput{
		PluginID: "contrib-demo", Name: "ctx", Text: "约定",
	}); err == nil || !strings.Contains(err.Error(), "未注册") {
		t.Fatalf("未注册 set 应拒绝: %v", err)
	}
	if _, err := h.preambleRegister(PreambleRegisterInput{
		PluginID: "contrib-demo", Name: "ctx", Band: "context", Modes: "robot",
	}); err != nil {
		t.Fatalf("preamble.register 失败: %v", err)
	}
	if _, err := h.preambleSet(PreambleSetInput{
		PluginID: "contrib-demo", Name: "ctx", Text: "项目约定:提交前跑测试",
	}); err != nil {
		t.Fatalf("preamble.set 失败: %v", err)
	}
	ctx := &app.TurnContext{App: a, Session: s, Bot: a.Bots[0],
		Message: &app.Message{ID: 43, ExecMode: app.ExecModeRobot}, Text: "继续"}
	if pre := ctx.Preamble(); !strings.Contains(pre, "【插件上下文 · ctx（插件 contrib-demo）】") ||
		!strings.Contains(pre, "项目约定:提交前跑测试") {
		t.Fatalf("preamble 应带插件段:\n%s", pre)
	}
	if err := h.Unload("contrib-demo"); err != nil {
		t.Fatal(err)
	}
	if pre := ctx.Preamble(); strings.Contains(pre, "项目约定") {
		t.Fatalf("卸载后不应残留注入:\n%s", pre)
	}
}
