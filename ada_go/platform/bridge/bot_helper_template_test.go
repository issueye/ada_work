package bridge_test

// bot-helper 的模板与说明书能力:
//   - bot_guide:告诉模型「机器人是什么」,并把「先查模板再建」写成流程第一步;
//   - bot_template_list:列出模板 key;
//   - bot_add 的 template 参数要真的透传。
//
// 这三件是用户明确要求的顺序:先说明 → 先查模板 → 用 key 建。

import (
	"strings"
	"testing"

	rpc "github.com/issueye/ada_go_v2/plugins/seam/host"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// TestTSBotHelperGuide 守住说明书存在且讲清了模板流程。
func TestTSBotHelperGuide(t *testing.T) {
	fake := &fakeBotHost{caps: rpc.Capabilities{Extensions: []string{"bot"}}}
	reg := mountBotHelper(t, fake)

	guide := callBot(t, reg, "bot_guide", "s1", map[string]any{})
	if guide.Status != seamtools.StatusOK {
		t.Fatalf("bot_guide 应成功: %+v", guide)
	}
	text := botText(guide)
	// 必须讲清:先查模板 → 用 template=key 建 → 显式字段优先。
	for _, want := range []string{"bot_template_list", "template=", "不能高于", "workspace", "orchestration"} {
		if !strings.Contains(text, want) {
			t.Fatalf("说明书缺少 %q:\n%s", want, text)
		}
	}
	// 说明书是只读知识,不该向后端发请求。
	if len(fake.params) != 0 {
		t.Fatalf("bot_guide 不该调用宿主: %+v", fake.params)
	}
}

// TestTSBotHelperTemplateList 守住模板清单与空态。
func TestTSBotHelperTemplateList(t *testing.T) {
	fake := &fakeBotHost{caps: rpc.Capabilities{Extensions: []string{"bot"}}, templates: []map[string]any{
		{"key": "searcher", "name": "检索员", "description": "擅长检索", "permission": "read-only"},
	}}
	reg := mountBotHelper(t, fake)

	res := callBot(t, reg, "bot_template_list", "s1", map[string]any{})
	if res.Status != seamtools.StatusOK {
		t.Fatalf("bot_template_list 应成功: %+v", res)
	}
	text := botText(res)
	t.Logf("DBG status=%v text=%q params=%+v", res.Status, botText(res), fake.params)
	for _, want := range []string{"searcher", "检索员", "擅长检索", "仅可查看"} {
		if !strings.Contains(text, want) {
			t.Fatalf("清单缺少 %q:\n%s", want, text)
		}
	}
}

// TestTSBotHelperTemplateListEmpty 守住空态给出可执行建议,而不是一句"没有"。
func TestTSBotHelperTemplateListEmpty(t *testing.T) {
	fake := &fakeBotHost{caps: rpc.Capabilities{Extensions: []string{"bot"}}}
	reg := mountBotHelper(t, fake)
	res := callBot(t, reg, "bot_template_list", "s1", map[string]any{})
	if res.Status != seamtools.StatusOK {
		t.Fatalf("空清单也应成功: %+v", res)
	}
	if !strings.Contains(botText(res), "没有机器人模板") {
		t.Fatalf("空态文案不符: %s", botText(res))
	}
}

// TestTSBotHelperAddPassesTemplate 守住 template 参数透传。
func TestTSBotHelperAddPassesTemplate(t *testing.T) {
	fake := &fakeBotHost{caps: rpc.Capabilities{Extensions: []string{"bot"}}}
	reg := mountBotHelper(t, fake)

	add := callBot(t, reg, "bot_add", "s1", map[string]any{
		"name": "新检索员", "template": "searcher",
	})
	if add.Status != seamtools.StatusOK {
		t.Fatalf("bot_add 失败: %+v", add)
	}
	if fake.params["template"] != "searcher" {
		t.Fatalf("template 参数没有透传: %+v", fake.params)
	}
}
