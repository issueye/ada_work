package bot

// host.skill.write 的身份、落点与「不覆盖」语义:回顾生成的技能只能写进
// 当前会话绑定的机器人私有技能目录。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// skillHostFixture 造两个机器人、两个会话绑定;家目录在临时目录下。
func skillHostFixture(t *testing.T) (*Supervisor, *app.App) {
	t.Helper()
	restore := app.Sandbox()
	t.Cleanup(restore)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "甲", Workspace: t.TempDir()},
		{ID: 2, Name: "乙", Workspace: t.TempDir()},
	}}
	s := &Supervisor{app: a, instances: map[string]*instance{
		"w1": {rpcBindings: map[string]rpcBinding{"sess-1": {BotID: 1}, "sess-2": {BotID: 2}}},
	}}
	return s, a
}

func mustSkillJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

const skillBody = "## 步骤\n1. 先看 4xx/5xx 分类：4xx 多为参数、权限或资源不存在，5xx 看服务端日志与依赖。" +
	"\n2. 在网关、应用、认证三处各取一条同一请求的日志，确认错误码是在哪一层被改写的。" +
	"\n3. 对照接口契约检查默认分支与异常分支是否都返回同一套错误码，避免框架默认页盖住业务错误。" +
	"\n4. 补一个同时覆盖 4xxx 与 5xxx 的回归测试，再更新文档里的错误码表与排查入口。"

// TestSkillHostWriteOwnership 守住:写进当前会话绑定的机器人目录、能读到,
// 同名再写不覆盖(返回 existing),别人的会话写不到我的目录。
func TestSkillHostWriteOwnership(t *testing.T) {
	s, a := skillHostFixture(t)
	w1 := s.instances["w1"]
	res, err := s.rpcSkillWrite(w1, mustSkillJSON(t, skillWriteParams{
		SessionID: "sess-1", Name: "登录错误码排查", ID: "login-error-check",
		Description: "遇到登录错误码不一致时按这套步骤排查", Body: skillBody,
	}))
	if err != nil {
		t.Fatalf("写入技能失败: %v", err)
	}
	got := res.(map[string]any)
	if asTestInt(got["written"]) != 1 {
		t.Fatalf("应写入 1 个技能: %+v", got)
	}
	path := filepath.Join(a.BotSkillDir(1), "login-error-check", "SKILL.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("技能文件没落盘: %v", err)
	}
	if !strings.Contains(string(data), "name: 登录错误码排查") ||
		!strings.Contains(string(data), "description: 遇到登录错误码不一致时按这套步骤排查") ||
		!strings.Contains(string(data), "## 步骤") {
		t.Fatalf("SKILL.md 内容不对:\n%s", data)
	}

	// 同名再写:不覆盖,返回 existing。
	res, err = s.rpcSkillWrite(w1, mustSkillJSON(t, skillWriteParams{
		SessionID: "sess-1", Name: "登录错误码排查", ID: "login-error-check",
		Description: "改描述", Body: skillBody,
	}))
	if err != nil {
		t.Fatalf("同名写入不应报错: %v", err)
	}
	got = res.(map[string]any)
	if asTestInt(got["written"]) != 0 || asTestInt(got["existing"]) != 1 {
		t.Fatalf("同名应跳过并标记 existing: %+v", got)
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(data) {
		t.Fatal("同名技能不应被覆盖")
	}

	// 乙的会话只能写乙自己的目录。
	if _, err := s.rpcSkillWrite(w1, mustSkillJSON(t, skillWriteParams{
		SessionID: "sess-2", Name: "乙的技能", ID: "yi-skill", Description: "只给乙", Body: skillBody,
	})); err != nil {
		t.Fatalf("乙写技能失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(1), "yi-skill", "SKILL.md")); !os.IsNotExist(err) {
		t.Fatal("乙的技能不该出现在甲的目录")
	}
}

// TestSkillHostWriteValidation 守住参数边界与身份校验。
func TestSkillHostWriteValidation(t *testing.T) {
	s, _ := skillHostFixture(t)
	w1 := s.instances["w1"]
	bad := []struct {
		name string
		in   skillWriteParams
	}{
		{"未知会话", skillWriteParams{SessionID: "sess-x", Name: "x", ID: "x", Description: "d", Body: skillBody}},
		{"缺名称", skillWriteParams{SessionID: "sess-1", ID: "x", Description: "d", Body: skillBody}},
		{"缺描述", skillWriteParams{SessionID: "sess-1", Name: "x", ID: "x", Body: skillBody}},
		{"正文太短", skillWriteParams{SessionID: "sess-1", Name: "x", ID: "x", Description: "d", Body: "太短"}},
		{"id 非法", skillWriteParams{SessionID: "sess-1", Name: "x", ID: "中文 id", Description: "d", Body: skillBody}},
	}
	for _, tc := range bad {
		if _, err := s.rpcSkillWrite(w1, mustSkillJSON(t, tc.in)); err == nil {
			t.Fatalf("%s 应报错", tc.name)
		}
	}
}

// TestSkillHostTouchUpdatesUsage 守住使用记录:skill_show 成功后才回填
// usageCount/lastUsedAt;没有来源边车的技能不凭空造边车。
func TestSkillHostTouchUpdatesUsage(t *testing.T) {
	s, a := skillHostFixture(t)
	w1 := s.instances["w1"]
	if _, err := s.rpcSkillWrite(w1, mustSkillJSON(t, skillWriteParams{
		SessionID: "sess-1", Name: "登录错误码排查", ID: "login-error-check",
		Description: "遇到登录错误码不一致时按这套步骤排查", Body: skillBody,
	})); err != nil {
		t.Fatalf("写入技能失败: %v", err)
	}
	dir := filepath.Join(a.BotSkillDir(1), "login-error-check")
	res, err := s.rpcSkillTouch(w1, mustSkillJSON(t, skillTouchParams{
		SessionID: "sess-1", ID: "bot/login-error-check",
	}))
	if err != nil {
		t.Fatalf("记录使用失败: %v", err)
	}
	got := res.(map[string]any)
	if got["ok"] != true || asTestInt(got["usageCount"]) != 1 {
		t.Fatalf("使用记录结果不对: %+v", got)
	}
	meta, found, _ := app.ReadSkillMeta(dir)
	if !found || meta.UsageCount != 1 || meta.LastUsedAt.IsZero() {
		t.Fatalf("边车没有回填使用记录: %+v", meta)
	}

	// 没有边车的技能(例如用户手工放进目录):touch 返回 ok=false,不造边车。
	bare := filepath.Join(a.BotSkillDir(1), "bare-skill")
	if err := os.MkdirAll(bare, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bare, "SKILL.md"), []byte("# bare\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = s.rpcSkillTouch(w1, mustSkillJSON(t, skillTouchParams{
		SessionID: "sess-1", ID: "bare-skill",
	}))
	if err != nil || res.(map[string]any)["ok"] != false {
		t.Fatalf("无边车技能应返回 ok=false: %+v %v", res, err)
	}
	if _, found, _ := app.ReadSkillMeta(bare); found {
		t.Fatal("不应为无边车技能凭空创建来源边车")
	}
}

func asTestInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return -1
}
