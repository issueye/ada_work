package app

// 合并润色:模型只整理结构,步骤行必须逐字保留;失败退回确定性合并。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeSkillPolisher struct {
	calls int
	req   SkillPolishRequest
	out   string
	err   error
}

func (f *fakeSkillPolisher) PolishSkill(ctx context.Context, req SkillPolishRequest) (string, error) {
	f.calls++
	f.req = req
	return f.out, f.err
}

// TestMergeSkillPolishesKeptBody 守住成功路径:模型润色后的正文写进保留者,
// 报告标记 Polished,源技能照常归档。
func TestMergeSkillPolishesKeptBody(t *testing.T) {
	a, _ := auditApp(t)
	createAuditSkill(t, a, "login-a", SkillOriginRetrospect)
	if _, err := createStockSkill(a, SkillCreateInput{
		Name: "login-b", ID: "login-b", Description: "遇到同类问题时按步骤排查",
		Body: auditBody + "\n5. 最后再检查一次错误码映射。", Origin: SkillOriginRetrospect,
		Scope: SkillScopeBot, BotID: 1,
	}); err != nil {
		t.Fatalf("创建源技能失败: %v", err)
	}
	polisher := &fakeSkillPolisher{}
	polisher.out = "## 登录排查\n\n先按错误码分层定位,再补齐回归。\n\n" +
		auditBody + "\n5. 最后再检查一次错误码映射。"
	a.SetSkillPolisher(polisher)

	cfg := DefaultSkillAuditConfig()
	cfg.Apply = true
	reports := a.RunSkillAuditOnce(time.Now(), cfg)
	if len(reports) != 1 || len(reports[0].Actions) != 1 {
		t.Fatalf("应执行 1 个合并动作: %+v", reports)
	}
	act := reports[0].Actions[0]
	if act.Kind != "merge" || !act.Polished || !strings.Contains(act.Reason, "正文已润色") {
		t.Fatalf("合并动作应标记已润色: %+v", act)
	}
	if polisher.calls != 1 || !strings.Contains(polisher.req.MergedBody, "最后再检查一次错误码映射") {
		t.Fatalf("润色请求内容不对: calls=%d req=%+v", polisher.calls, polisher.req)
	}
	kept, _ := os.ReadFile(filepath.Join(a.BotSkillDir(1), "login-a", "SKILL.md"))
	if !strings.Contains(string(kept), "先按错误码分层定位") || !strings.Contains(string(kept), "最后再检查一次错误码映射") {
		t.Fatalf("保留者应采用润色后的正文:\n%s", kept)
	}
	if !strings.HasPrefix(string(kept), "---\n") {
		t.Fatalf("frontmatter 应保留在正文前:\n%s", kept)
	}
}

// TestMergeSkillPolishFailureFallsBack 守住失败路径:模型输出缺步骤时整次润色作废,
// 合并仍按确定性结果完成,并在报告里留下原因。
func TestMergeSkillPolishFailureFallsBack(t *testing.T) {
	a, _ := auditApp(t)
	createAuditSkill(t, a, "login-a", SkillOriginRetrospect)
	if _, err := createStockSkill(a, SkillCreateInput{
		Name: "login-b", ID: "login-b", Description: "遇到同类问题时按步骤排查",
		Body: auditBody + "\n5. 最后再检查一次错误码映射。", Origin: SkillOriginRetrospect,
		Scope: SkillScopeBot, BotID: 1,
	}); err != nil {
		t.Fatalf("创建源技能失败: %v", err)
	}
	a.SetSkillPolisher(&fakeSkillPolisher{out: "## 只剩标题\n\n步骤全丢了,但长度够长。" +
		strings.Repeat("补", 200)})
	cfg := DefaultSkillAuditConfig()
	cfg.Apply = true
	reports := a.RunSkillAuditOnce(time.Now(), cfg)
	if len(reports) != 1 || len(reports[0].Actions) != 1 {
		t.Fatalf("润色失败不应阻止合并: %+v", reports)
	}
	act := reports[0].Actions[0]
	if act.Polished || !strings.Contains(act.Reason, "润色失败") {
		t.Fatalf("应以未润色状态记录失败原因: %+v", act)
	}
	kept, _ := os.ReadFile(filepath.Join(a.BotSkillDir(1), "login-a", "SKILL.md"))
	if !strings.Contains(string(kept), "最后再检查一次错误码映射") {
		t.Fatalf("应保留确定性合并结果:\n%s", kept)
	}
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(1), "login-b")); !os.IsNotExist(err) {
		t.Fatal("源技能仍应归档")
	}
}

// TestMergeSkillPolishDisabled 守住关闭开关:不调用模型,只做确定性合并。
func TestMergeSkillPolishDisabled(t *testing.T) {
	a, _ := auditApp(t)
	createAuditSkill(t, a, "login-a", SkillOriginRetrospect)
	if _, err := createStockSkill(a, SkillCreateInput{
		Name: "login-b", ID: "login-b", Description: "遇到同类问题时按步骤排查",
		Body: auditBody + "\n5. 最后再检查一次错误码映射。", Origin: SkillOriginRetrospect,
		Scope: SkillScopeBot, BotID: 1,
	}); err != nil {
		t.Fatalf("创建源技能失败: %v", err)
	}
	polisher := &fakeSkillPolisher{out: "不应被调用"}
	a.SetSkillPolisher(polisher)
	cfg := DefaultSkillAuditConfig()
	cfg.Apply = true
	cfg.Polish = false
	reports := a.RunSkillAuditOnce(time.Now(), cfg)
	if len(reports) != 1 || len(reports[0].Actions) != 1 || reports[0].Actions[0].Polished {
		t.Fatalf("关闭润色后不应调用模型: %+v", reports)
	}
	if polisher.calls != 0 {
		t.Fatalf("关闭润色后仍调用了模型: %d", polisher.calls)
	}
}

// TestSkillPolisherUsesActiveProvider 守住真实 HTTP 路径:按当前供应商拼
// /chat/completions,带 Bearer 密钥,响应正文写回技能。
func TestSkillPolisherUsesActiveProvider(t *testing.T) {
	a, _ := auditApp(t)
	createAuditSkill(t, a, "http-a", SkillOriginRetrospect)
	if _, err := createStockSkill(a, SkillCreateInput{
		Name: "http-b", ID: "http-b", Description: "遇到同类问题时按步骤排查",
		Body: auditBody + "\n5. 最后再检查一次错误码映射。", Origin: SkillOriginRetrospect,
		Scope: SkillScopeBot, BotID: 1,
	}); err != nil {
		t.Fatalf("创建源技能失败: %v", err)
	}
	var path, auth string
	var request struct {
		Model    string `json:"model"`
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&request)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"## 登录排查\n\n先按错误码分层定位。\n\n` +
			`1. 先区分 4xx 与 5xx：4xx 多为参数或权限，5xx 看服务端日志与依赖。\n` +
			`2. 在网关、应用、认证三处各取一条同一请求的日志，确认错误码在哪一层被改写。\n` +
			`3. 对照接口契约检查默认分支与异常分支是否都返回同一套错误码，避免框架默认页盖住业务错误。\n` +
			`4. 补一个同时覆盖 4xxx 与 5xxx 的回归测试，并更新文档里的错误码表与排查入口。\n` +
			`5. 最后再检查一次错误码映射。` + `"}}]}`))
	}))
	defer srv.Close()
	a.Prefs.Providers = []Provider{{
		ID: "p1", Name: "测试供应商", Kind: "openai",
		Endpoint: srv.URL + "/v1", APIKey: "secret", Model: "test-model",
	}}
	a.Prefs.ActiveProvider = "p1"
	a.Prefs.SyncLegacy()

	cfg := DefaultSkillAuditConfig()
	cfg.Apply = true
	reports := a.RunSkillAuditOnce(time.Now(), cfg)
	if len(reports) != 1 || len(reports[0].Actions) != 1 || !reports[0].Actions[0].Polished {
		t.Fatalf("真实 HTTP 润色应成功: %+v", reports)
	}
	if path != "/v1/chat/completions" || auth != "Bearer secret" || request.Model != "test-model" {
		t.Fatalf("请求不对: path=%q auth=%q model=%q", path, auth, request.Model)
	}
	kept, _ := os.ReadFile(filepath.Join(a.BotSkillDir(1), "http-a", "SKILL.md"))
	if !strings.Contains(string(kept), "先按错误码分层定位") || !strings.Contains(string(kept), "最后再检查一次错误码映射") {
		t.Fatalf("保留者应采用 HTTP 润色结果:\n%s", kept)
	}
}

// TestCleanPolishedBodyRejectsLossyOutput 守住输出校验:缺步骤、带 frontmatter、
// 被代码围栏包住但不能丢步骤。
func TestCleanPolishedBodyRejectsLossyOutput(t *testing.T) {
	merged := "## 步骤\n1. 先看日志。\n2. 再看指标。"
	for _, tc := range []struct {
		name, out string
		wantErr   bool
	}{
		{"保留步骤", "## 排查\n\n先看日志。\n\n1. 先看日志。\n2. 再看指标。", false},
		{"代码围栏", "```markdown\n## 排查\n\n1. 先看日志。\n2. 再看指标。\n```", false},
		{"缺步骤", "## 排查\n\n只保留了第一步:\n1. 先看日志。", true},
		{"带 frontmatter", "---\nname: x\n---\n\n1. 先看日志。\n2. 再看指标。", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := cleanPolishedBody(tc.out, merged)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err=%v wantErr=%v", err, tc.wantErr)
			}
		})
	}
}
