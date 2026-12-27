package app

// 生成侧门禁(记忆批 C):密钥/PII 拒绝、跨块/块↔Store 近重复
// 拒绝、重要度 5 上限降级、回顾技能结构/同主题校验。用户手写
// 不受门禁。

import (
	"strings"
	"testing"

	"ada_chat/internal/memory"
)

func TestGeneratedMemoryGateSecretsAndNearDup(t *testing.T) {
	a, bot := blocksApp(t)
	// 密钥/PII:生成侧拒绝且不回显命中值;用户手写不受门禁。
	secret := "部署密钥是 sk-1234567890abcdefghij 不要外传"
	if _, err := a.AppendMemoryBlock(bot.ID, BlockUser, secret, "回顾", 4, ""); err == nil {
		t.Fatal("含密钥的生成记忆应被拒绝")
	} else if strings.Contains(err.Error(), "sk-1234") {
		t.Fatalf("错误不应回显密钥值: %v", err)
	}
	if _, err := a.AppendMemoryBlock(bot.ID, BlockUser, "联系电话 13812345678", "机器人", 3, ""); err == nil {
		t.Fatal("含手机号的生成记忆应被拒绝")
	}
	// 跨块近重复:同一事实先落 user,再落 project 应被拦并点名。
	if _, err := a.AppendMemoryBlock(bot.ID, BlockUser, "用户偏好简体中文沟通,时区亚洲上海", "回顾", 4, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AppendMemoryBlock(bot.ID, BlockProject, "用户偏好简体中文沟通,时区为亚洲上海", "回顾", 4, ""); err == nil {
		t.Fatal("跨块近重复应被拒绝")
	} else if !strings.Contains(err.Error(), "近重复") {
		t.Fatalf("应明示近重复: %v", err)
	}
	// 同块同文:走去重更新,不被门禁误拦。
	res, err := a.AppendMemoryBlock(bot.ID, BlockUser, "用户偏好简体中文沟通,时区亚洲上海", "回顾", 4, "")
	if err != nil || !res.Deduped {
		t.Fatalf("同块同文应去重更新: %+v %v", res, err)
	}
	// 块 ↔ Store:块里已有的事实再写 Store 被拦;Store 已有的再落块被拦。
	if err := a.CheckGeneratedMemory(bot.ID, "用户偏好简体中文沟通,时区亚洲上海", ""); err == nil {
		t.Fatal("块已有事实写 Store 应被拒绝")
	}
	if _, _, err := a.Memory().Write(memory.BotScope(bot.ID), "项目用 Go 单二进制交付桌面工具", nil, 3, "agent"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AppendMemoryBlock(bot.ID, BlockProject, "项目用 Go 单二进制交付桌面工具", "回顾", 3, ""); err == nil {
		t.Fatal("Store 已有事实落块应被拒绝")
	}
	// 不相关事实正常写入。
	if _, err := a.AppendMemoryBlock(bot.ID, BlockProject, "发布走 GitHub Release 未签名需手动放行", "回顾", 3, ""); err != nil {
		t.Fatalf("不相关事实不应被误拦: %v", err)
	}
}

func TestGeneratedMemoryImportanceCap(t *testing.T) {
	a, bot := blocksApp(t)
	// user 块容量 2000,钉死上限 2 条:第三条重要度 5 降为 4。
	facts := []string{
		"铁律一:不自行推送远端仓库",
		"铁律二:删除文件必须先确认",
		"铁律三:密钥不进代码仓库",
	}
	var last AppendBlockResult
	for i, fact := range facts {
		res, err := a.AppendMemoryBlock(bot.ID, BlockUser, fact, "回顾", 5, "")
		if err != nil {
			t.Fatal(err)
		}
		if i < 2 && res.ImportanceDowngraded {
			t.Fatalf("第 %d 条未达上限不应降级", i+1)
		}
		last = res
	}
	if !last.ImportanceDowngraded {
		t.Fatal("超过钉死上限应降级并明示")
	}
	v, _ := a.readBlock(bot.ID, BlockUser, "")
	pinned := 0
	for _, e := range v.Entries {
		if e.Importance >= 5 {
			pinned++
		}
	}
	if pinned != 2 {
		t.Fatalf("钉死条目应封顶 2 条,实际 %d: %+v", pinned, v.Entries)
	}
}

func TestGeneratedSkillGate(t *testing.T) {
	a, bot := blocksApp(t)
	body := "## 步骤\n1. 先看错误码区分客户端与服务端问题。\n2. 对照日志定位改写层。\n3. 补回归测试确认修复。"
	// 结构校验:无步骤行拒绝。
	if _, err := a.CreateSkill(SkillCreateInput{
		Name: "空泛技能", ID: "vague", Description: "什么时候用",
		Body:   strings.Repeat("这是一段没有步骤的散文。", 20),
		Origin: SkillOriginRetrospect, Scope: SkillScopeBot, BotID: bot.ID,
	}); err == nil {
		t.Fatal("无步骤的回顾技能应被拒绝")
	}
	// 密钥扫描拒绝。
	if _, err := a.CreateSkill(SkillCreateInput{
		Name: "带密钥技能", ID: "with-secret", Description: "部署时用",
		Body:   body + "\n4. 使用 token=abcdefgh12345678 登录。",
		Origin: SkillOriginRetrospect, Scope: SkillScopeBot, BotID: bot.ID,
	}); err == nil {
		t.Fatal("含密钥的回顾技能应被拒绝")
	}
	// 正常生成;同主题换 id 再生成被拦并点名已有 id。
	if _, err := a.CreateSkill(SkillCreateInput{
		Name: "登录错误排查", ID: "login-check", Description: "登录报错时排查",
		Body: body, Origin: SkillOriginRetrospect, Scope: SkillScopeBot, BotID: bot.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateSkill(SkillCreateInput{
		Name: "登录故障处理", ID: "login-troubleshoot", Description: "登录报错时处理",
		Body: body, Origin: SkillOriginRetrospect, Scope: SkillScopeBot, BotID: bot.ID,
	}); err == nil {
		t.Fatal("同主题换 id 生成第二个应被拒绝")
	} else if !strings.Contains(err.Error(), "login-check") {
		t.Fatalf("应点名已有技能 id: %v", err)
	}
	// 同 id 走 existing 不覆盖口径,不被门禁误报同主题。
	res, err := a.CreateSkill(SkillCreateInput{
		Name: "登录错误排查", ID: "login-check", Description: "登录报错时排查",
		Body: body, Origin: SkillOriginRetrospect, Scope: SkillScopeBot, BotID: bot.ID,
	})
	if len(res.Existing) != 1 {
		t.Fatalf("同 id 应走 existing: %+v %v", res, err)
	}
	// 用户手建同主题不受门禁。
	if _, err := a.CreateSkill(SkillCreateInput{
		Name: "我的登录排查", ID: "my-login", Description: "登录报错时排查",
		Body: body, Origin: SkillOriginUser, Scope: SkillScopeBot, BotID: bot.ID,
	}); err != nil {
		t.Fatalf("用户手建不应被门禁拦: %v", err)
	}
}
