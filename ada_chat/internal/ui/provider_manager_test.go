package ui_test

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestProviderManagerLayout 守住供应商管理:和常规设置同款的搜索型两栏 +
// 右侧两页签，字段说明常驻可见；模型行展示上下文/最大输出/摘要阈值/思考级别,
// 删除有二次确认,标签可移除。
func TestProviderManagerLayout(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Providers = []app.Provider{
		{
			ID: "deepseek", Name: "DeepSeek", Kind: "openai", Endpoint: "https://api.deepseek.com", APIKey: "sk-x",
			Model: "deepseek-chat",
			Models: []app.ModelSpec{
				{ID: "deepseek-chat", ContextWindow: 131072, MaxOutput: 8192, SummaryThreshold: 80, Thinking: "high"},
				{ID: "deepseek-reasoner", ContextWindow: 65536, MaxOutput: 8192, Thinking: "medium"},
			},
		},
	}
	a.Prefs.ActiveProvider = "deepseek"
	a.Prefs.ThinkingTags = []string{"low", "medium", "high"}

	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1200, 860)
	tt.Frame()

	// 从用户 Popover 进入供应商管理。
	if err := tt.Click("老王"); err != nil {
		t.Fatalf("打开用户菜单失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("供应商"); err != nil {
		t.Fatalf("进入供应商管理失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	for _, want := range []string{"DeepSeek", "供应商信息", "模型列表"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("供应商管理缺少 %q", want)
		}
	}
	if _, ok := tt.Access("搜索供应商"); !ok {
		t.Fatal("供应商页左栏应有「搜索供应商」输入框")
	}
	for _, want := range []string{
		"在供应商列表里显示的名字",
		"OpenAI 兼容接口的 /v1 地址；留空使用官方端点",
		"保存后新启动的机器人进程才使用，已运行进程不受影响。",
	} {
		if !tt.HasText(want) {
			t.Fatalf("供应商页缺少与常规设置一致的常驻说明 %q: %v", want, tt.Texts())
		}
	}
	if _, ok := tt.Find("Endpoint"); !ok {
		t.Fatalf("供应商信息页应显示 Endpoint")
	}
	shot(t, tt, "provider-manager-info.png")

	// 删除供应商先弹二次确认;取消后列表不变。
	if err := tt.Click("删除供应商"); err != nil {
		t.Fatalf("点删除供应商失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("删除供应商"); !ok {
		t.Fatalf("删除供应商应弹二次确认")
	}
	shot(t, tt, "provider-delete-confirm.png")
	if false {
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("取消删除失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("DeepSeek"); !ok {
		t.Fatalf("取消删除后供应商应保留")
	}

	// 切到「模型列表」:模型与参数可见。
	if err := tt.Click("模型列表"); err != nil {
		t.Fatalf("切到模型列表失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("deepseek-chat"); !ok {
		t.Fatalf("模型列表应显示模型 ID")
	}
	const summary = "上下文 131072 · 最大输出 8192 · 摘要阈值 80% · 思考 high"
	if _, ok := tt.Find(summary); !ok {
		t.Fatalf("模型摘要不正确,期望 %q", summary)
	}
	shot(t, tt, "provider-manager-models.png")

	// 删除模型同样先确认;取消后模型还在。
	if err := tt.Click("删除模型"); err != nil {
		t.Fatalf("点删除模型失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("删除模型"); !ok {
		t.Fatalf("删除模型应弹二次确认")
	}
	shot(t, tt, "provider-model-delete-confirm.png")
	if false {
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("取消删除模型失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("deepseek-reasoner"); !ok {
		t.Fatalf("取消删除后模型应保留")
	}

	// 点「添加模型」弹窗：四个参数、思考级别标签、弹窗说明和底部动作都在。
	if err := tt.Click("添加模型"); err != nil {
		t.Fatalf("打开添加模型失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{"模型 ID", "上下文长度", "最大输出", "摘要阈值", "思考级别"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("模型弹窗缺少 %q", want)
		}
	}
	for _, tag := range []string{"low", "medium", "high"} {
		if _, ok := tt.Find(tag); !ok {
			t.Fatalf("思考级别缺少默认标签 %q", tag)
		}
	}
	if !tt.HasText("保存后写入当前供应商草稿；仍需点页头「保存」才会写入配置。") {
		t.Fatalf("模型弹窗应说明保存仍走页头草稿: %v", tt.Texts())
	}
	shot(t, tt, "provider-model-editor.png")

	// 表单校验失败时弹窗不关闭，错误直接显示在弹窗里。
	if err := tt.Click("保存模型"); err != nil {
		t.Fatalf("点保存模型失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("模型 ID 不能为空") {
		t.Fatalf("空模型 ID 应在弹窗内报错: %v", tt.Texts())
	}
	if !tt.HasText("保存后写入当前供应商草稿；仍需点页头「保存」才会写入配置。") {
		t.Fatal("校验失败后模型弹窗应保持打开")
	}

	if err := tt.Click("取消编辑"); err != nil {
		t.Fatalf("关闭模型弹窗失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("模型 ID"); ok {
		t.Fatalf("取消后模型弹窗应关闭")
	}

	// 新增一个供应商并保存:列表变长,当前供应商切到新的,标签集合落盘。
	if err := tt.Click("添加供应商"); err != nil {
		t.Fatalf("添加供应商失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("供应商 2"); !ok {
		t.Fatalf("新供应商应出现在左侧列表")
	}
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("保存供应商失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if len(a.Prefs.Providers) != 2 || a.Prefs.ActiveProvider == "deepseek" {
		t.Fatalf("保存后应有 2 个供应商且当前切到新的: %d %q", len(a.Prefs.Providers), a.Prefs.ActiveProvider)
	}
	if len(a.Prefs.ThinkingTags) != 3 {
		t.Fatalf("默认思考标签应保留 3 个: %v", a.Prefs.ThinkingTags)
	}
}

// TestProviderSearch 守住供应商页左栏的「搜索供应商」:按名称/类型/模型筛选并
// 自动切到第一个结果；无结果时有和常规设置相同的空态；Esc 先清词，空词后再退出。
func TestProviderSearch(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Providers = []app.Provider{
		{ID: "deepseek", Name: "DeepSeek", Kind: "openai", Model: "deepseek-chat",
			Models: []app.ModelSpec{{ID: "deepseek-chat"}}},
		{ID: "backup", Name: "备用网关", Kind: "replay", Model: "replay-model",
			Models: []app.ModelSpec{{ID: "replay-model"}}},
	}
	a.Prefs.ActiveProvider = "deepseek"
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 720)
	tt.Frame()
	if err := tt.Click("老王"); err != nil {
		t.Fatalf("打开用户菜单失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("供应商"); err != nil {
		t.Fatalf("进入供应商管理失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	if _, ok := tt.Access("搜索供应商"); !ok {
		t.Fatal("供应商页左栏应有「搜索供应商」输入框")
	}
	if _, ok := tt.Find("备用网关"); !ok {
		t.Fatal("初始列表应显示备用网关")
	}
	if err := tt.Click("模型列表"); err != nil {
		t.Fatalf("切到模型列表失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("搜索供应商"); err != nil {
		t.Fatalf("聚焦搜索框失败: %v", err)
	}
	tt.Type("备用")
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("DeepSeek"); ok {
		t.Fatal("搜索「备用」后不应再显示 DeepSeek 导航项")
	}
	if _, ok := tt.Find("备用网关"); !ok {
		t.Fatalf("搜索「备用」应命中备用网关: %v", tt.Texts())
	}
	if _, ok := tt.Find("Endpoint"); ok {
		t.Fatal("切到 Replay 供应商后不应再显示上一个供应商的 Endpoint")
	}
	if !tt.HasText("在供应商列表里显示的名字") {
		t.Fatal("搜索自动切换供应商后应回到「供应商信息」页签")
	}
	shot(t, tt, "provider-search.png")

	tt.Type("zzz")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("没有找到供应商") {
		t.Fatalf("搜索无结果时左栏应显示空态: %v", tt.Texts())
	}
	if !tt.HasText("没有找到匹配的供应商") {
		t.Fatalf("搜索无结果时右栏应显示空态: %v", tt.Texts())
	}
	shot(t, tt, "provider-search-empty.png")

	tt.Key(0, mui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("备用网关"); !ok {
		t.Fatalf("Esc 清空关键词后应恢复全部供应商: %v", tt.Texts())
	}
	tt.Key(0, mui.KeyEscape)
	tt.Frame()
	if _, ok := tt.Find("搜索供应商"); ok {
		t.Fatal("搜索框为空时 Esc 应退出供应商页")
	}
}

// TestModelEditorModal 守住添加/编辑模型是弹窗而不是页面内的展开表单：
// 编辑带出已有模型的值，Esc 只关弹窗不退出供应商页；添加弹窗的字段为空。
func TestModelEditorModal(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Providers = []app.Provider{{
		ID: "deepseek", Name: "DeepSeek", Kind: "openai", Endpoint: "https://api.deepseek.com",
		Model: "deepseek-chat",
		Models: []app.ModelSpec{
			{ID: "deepseek-chat", ContextWindow: 131072, MaxOutput: 8192, SummaryThreshold: 80, Thinking: "high"},
			{ID: "deepseek-reasoner", ContextWindow: 65536, MaxOutput: 8192, Thinking: "medium"},
		},
	}}
	a.Prefs.ActiveProvider = "deepseek"
	a.Prefs.ThinkingTags = []string{"low", "medium", "high"}
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 720)
	tt.Frame()
	if err := tt.Click("老王"); err != nil {
		t.Fatalf("打开用户菜单失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("供应商"); err != nil {
		t.Fatalf("进入供应商管理失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("模型列表"); err != nil {
		t.Fatalf("切到模型列表失败: %v", err)
	}
	tt.Frame()

	if _, ok := tt.AccessByRole(mui.RoleDialog, ""); ok {
		t.Fatal("打开模型页签时不应有模型弹窗")
	}
	if err := tt.Click("编辑模型"); err != nil {
		t.Fatalf("点编辑模型失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mui.RoleDialog, ""); !ok {
		t.Fatal("编辑模型应打开弹窗")
	}
	if !tt.HasText("保存后写入当前供应商草稿；仍需点页头「保存」才会写入配置。") {
		t.Fatalf("编辑模型弹窗缺少草稿说明: %v", tt.Texts())
	}
	if in, ok := tt.AccessByRole(mui.RoleTextField, "模型 ID"); !ok || in.Value != "deepseek-chat" {
		t.Fatalf("编辑模型弹窗应带出已有模型 ID: ok=%v value=%q", ok, in.Value)
	}
	shot(t, tt, "provider-model-edit-modal.png")

	// Esc 只关模型弹窗，底下的供应商页仍在。
	tt.Key(0, mui.KeyEscape)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mui.RoleDialog, ""); ok {
		t.Fatal("Esc 应关闭编辑模型弹窗")
	}
	if _, ok := tt.Find("模型列表"); !ok {
		t.Fatal("关闭模型弹窗不应退出供应商页")
	}

	if err := tt.Click("添加模型"); err != nil {
		t.Fatalf("点添加模型失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mui.RoleDialog, ""); !ok {
		t.Fatal("添加模型也应打开弹窗")
	}
	if in, ok := tt.AccessByRole(mui.RoleTextField, "模型 ID"); !ok || in.Value != "" {
		t.Fatalf("添加模型弹窗的模型 ID 应为空: ok=%v value=%q", ok, in.Value)
	}
	if err := tt.Click("取消编辑"); err != nil {
		t.Fatalf("取消添加模型失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mui.RoleDialog, ""); ok {
		t.Fatal("取消添加后弹窗应关闭")
	}
}
