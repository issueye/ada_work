package ui_test

import (
	mygoui "github.com/egoist/mygo/ui"
	"testing"
	"time"

	"ada_chat/internal/hostui"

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
	tt := hostui.NewTester(u.Root(), 1200, 860)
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
		"修改会立即写入配置，新启动的机器人进程才会使用，已运行进程不受影响。",
	} {
		if !tt.HasText(want) {
			t.Fatalf("供应商页缺少与常规设置一致的常驻说明 %q: %v", want, tt.Texts())
		}
	}
	if _, ok := tt.Find("Endpoint"); !ok {
		t.Fatalf("供应商信息页应显示 Endpoint")
	}
	// 所有修改即时生效，页头不再提供取消/保存按钮。
	for _, gone := range []string{"取消", "保存"} {
		if _, ok := tt.AccessByRole(mygoui.RoleButton, gone); ok {
			t.Fatalf("供应商页头不应再提供 %q 按钮", gone)
		}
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
	const modelNote = "保存后立即写入供应商配置；新启动的机器人进程才使用新参数，已运行进程不受影响。"
	if !tt.HasText(modelNote) {
		t.Fatalf("模型弹窗应说明保存后立即生效: %v", tt.Texts())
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
	if !tt.HasText(modelNote) {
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

	// 新增供应商改为弹窗：点 + 只打开对话框，不提前往列表塞默认供应商。
	if err := tt.Click("添加供应商"); err != nil {
		t.Fatalf("打开添加供应商弹窗失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mygoui.RoleDialog, ""); !ok {
		t.Fatal("添加供应商应打开弹窗")
	}
	const providerNote = "确认后立即写入配置并生效；新启动的机器人进程才会使用新配置，已运行进程不受影响。"
	if !tt.HasText(providerNote) {
		t.Fatalf("添加供应商弹窗应说明确认后立即生效: %v", tt.Texts())
	}
	if name, ok := tt.AccessByRole(mygoui.RoleTextField, "名称"); !ok || name.Value != "" {
		t.Fatalf("添加供应商弹窗的名称应为空: ok=%v value=%q", ok, name.Value)
	}
	if _, ok := tt.Find("供应商 2"); ok {
		t.Fatal("未确认前不应生成默认供应商或改动左侧列表")
	}
	shot(t, tt, "provider-add-modal.png")

	// 名称必填：校验失败时弹窗不关闭，也不生成草稿项。
	if err := tt.Click("确认添加"); err != nil {
		t.Fatalf("点确认添加失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("供应商名称不能为空") {
		t.Fatalf("空名称应在供应商弹窗内报错: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(mygoui.RoleDialog, ""); !ok {
		t.Fatal("校验失败后添加供应商弹窗应保持打开")
	}
	name, _ := tt.AccessByRole(mygoui.RoleTextField, "名称")
	tt.ClickAt(name.Bounds.X+name.Bounds.W/2, name.Bounds.Y+name.Bounds.H/2)
	tt.Type("备用网关")
	endpoint, _ := tt.AccessByRole(mygoui.RoleTextField, "Endpoint")
	tt.ClickAt(endpoint.Bounds.X+endpoint.Bounds.W/2, endpoint.Bounds.Y+endpoint.Bounds.H/2)
	tt.Type("https://api.example.com/v1")
	tt.Frame()
	if err := tt.Click("确认添加"); err != nil {
		t.Fatalf("确认添加供应商失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mygoui.RoleDialog, ""); ok {
		t.Fatal("保存通过后添加供应商弹窗应关闭")
	}
	if _, ok := tt.Find("备用网关"); !ok {
		t.Fatalf("新供应商应出现在左侧列表与详情: %v", tt.Texts())
	}
	if _, ok := tt.Find("供应商 2"); ok {
		t.Fatal("不应再生成占位名称「供应商 2」")
	}
	// 确认即生效：无需页头保存，偏好列表立即变长且当前供应商切到新的。
	if len(a.Prefs.Providers) != 2 || a.Prefs.ActiveProvider == "deepseek" {
		t.Fatalf("确认添加后应立即有 2 个供应商且当前切到新的: %d %q", len(a.Prefs.Providers), a.Prefs.ActiveProvider)
	}
	added := a.Prefs.Providers[1]
	if added.Name != "备用网关" || added.Kind != "openai" || added.Endpoint != "https://api.example.com/v1" {
		t.Fatalf("新增供应商字段不正确: %+v", added)
	}
	if len(a.Prefs.ThinkingTags) != 3 {
		t.Fatalf("默认思考标签应保留 3 个: %v", a.Prefs.ThinkingTags)
	}
	shot(t, tt, "provider-manager-added.png")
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
	tt := hostui.NewTester(u.Root(), 980, 720)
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

	tt.Key(0, mygoui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("备用网关"); !ok {
		t.Fatalf("Esc 清空关键词后应恢复全部供应商: %v", tt.Texts())
	}
	tt.Key(0, mygoui.KeyEscape)
	tt.Frame()
	if _, ok := tt.Find("搜索供应商"); ok {
		t.Fatal("搜索框为空时 Esc 应退出供应商页")
	}
}

// TestProviderEditorModal 守住修改供应商走弹窗且确认即生效：详情页只读，
// 只展示配置摘要；修改弹窗带出现有值，Esc/取消不改配置，非法输入在弹窗内
// 报错且不落盘，确认后立即写入 Prefs 并落盘，且不丢模型列表与当前模型。
func TestProviderEditorModal(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Providers = []app.Provider{{
		ID: "deepseek", Name: "DeepSeek", Kind: "openai",
		Endpoint: "https://api.deepseek.com", APIKey: "sk-demo-secret",
		Model: "deepseek-chat",
		Models: []app.ModelSpec{
			{ID: "deepseek-chat", ContextWindow: 131072, MaxOutput: 8192, SummaryThreshold: 80, Thinking: "high"},
			{ID: "deepseek-reasoner", ContextWindow: 65536, MaxOutput: 8192, Thinking: "medium"},
		},
	}}
	a.Prefs.ActiveProvider = "deepseek"
	a.Prefs.ThinkingTags = []string{"low", "medium", "high"}
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1200, 860)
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

	// 详情页不再内嵌可编辑输入框：显示配置摘要，修改入口是页头按钮。
	for _, readonly := range []string{"名称", "Endpoint", "API Key"} {
		if _, ok := tt.AccessByRole(mygoui.RoleTextField, readonly); ok {
			t.Fatalf("供应商详情页不应再内嵌可编辑字段 %q", readonly)
		}
	}
	if !tt.HasText("https://api.deepseek.com") || !tt.HasText("已设置（隐藏显示）") {
		t.Fatalf("详情页应展示 Endpoint 与 API Key 设置状态: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "修改供应商"); !ok {
		t.Fatal("供应商详情页应提供「修改供应商」入口")
	}

	if err := tt.Click("修改供应商"); err != nil {
		t.Fatalf("打开修改供应商弹窗失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mygoui.RoleDialog, ""); !ok {
		t.Fatal("修改供应商应打开弹窗")
	}
	if !tt.HasText("确认后立即写入配置并生效；新启动的机器人进程才会使用新配置，已运行进程不受影响。") {
		t.Fatalf("修改弹窗应说明确认后立即生效: %v", tt.Texts())
	}
	name, ok := tt.AccessByRole(mygoui.RoleTextField, "名称")
	if !ok || name.Value != "DeepSeek" {
		t.Fatalf("修改弹窗应带出现有名称: ok=%v value=%q", ok, name.Value)
	}
	endpoint, ok := tt.AccessByRole(mygoui.RoleTextField, "Endpoint")
	if !ok || endpoint.Value != "https://api.deepseek.com" {
		t.Fatalf("修改弹窗应带出现有 Endpoint: ok=%v value=%q", ok, endpoint.Value)
	}
	if _, ok := tt.AccessByRole(mygoui.RoleTextField, "API Key"); !ok {
		t.Fatal("修改弹窗应带出 API Key 输入框（默认隐藏显示）")
	}
	shot(t, tt, "provider-edit-modal.png")

	// Esc 只取消供应商弹窗，供应商整页、草稿与已保存配置都不变。
	tt.Key(0, mygoui.KeyEscape)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mygoui.RoleDialog, ""); ok {
		t.Fatal("Esc 应关闭修改供应商弹窗")
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "修改供应商"); !ok {
		t.Fatal("Esc 只关闭弹窗，不应退出供应商页")
	}
	if a.Prefs.Providers[0].Name != "DeepSeek" {
		t.Fatalf("取消弹窗不应改写已保存配置: %+v", a.Prefs.Providers[0])
	}

	if err := tt.Click("修改供应商"); err != nil {
		t.Fatalf("重新打开修改供应商弹窗失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	replace := func(label, value string) {
		t.Helper()
		info, ok := tt.AccessByRole(mygoui.RoleTextField, label)
		if !ok {
			t.Fatalf("找不到输入框 %q", label)
		}
		tt.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
		tt.Key(mygoui.Cmd, mygoui.KeyA)
		tt.Type(value)
		tt.Frame()
	}
	replace("名称", "DeepSeek Pro")
	replace("Endpoint", "not-a-url")
	if err := tt.Click("确认修改"); err != nil {
		t.Fatalf("提交非法 Endpoint 失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Endpoint 必须是 http(s) 地址") {
		t.Fatalf("非法 Endpoint 应在弹窗内报错: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(mygoui.RoleDialog, ""); !ok {
		t.Fatal("校验失败后修改供应商弹窗应保持打开")
	}
	if a.Prefs.Providers[0].Name != "DeepSeek" || a.Prefs.Providers[0].Endpoint != "https://api.deepseek.com" {
		t.Fatalf("校验失败不应改写 Prefs: %+v", a.Prefs.Providers[0])
	}

	replace("Endpoint", "https://api.example.com/v1")
	if err := tt.Click("确认修改"); err != nil {
		t.Fatalf("确认修改供应商失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mygoui.RoleDialog, ""); ok {
		t.Fatal("校验通过后修改供应商弹窗应关闭")
	}
	if !tt.HasText("DeepSeek Pro") || !tt.HasText("https://api.example.com/v1") {
		t.Fatalf("确认后详情页应显示修改后的名称与 Endpoint: %v", tt.Texts())
	}
	saved := a.Prefs.Providers[0]
	if saved.Name != "DeepSeek Pro" || saved.Endpoint != "https://api.example.com/v1" || saved.APIKey != "sk-demo-secret" {
		t.Fatalf("确认修改后应立即写入 Prefs: %+v", saved)
	}
	if saved.ID != "deepseek" || saved.Model != "deepseek-chat" || len(saved.Models) != 2 {
		t.Fatalf("修改基本信息不应改动供应商 ID、当前模型或模型列表: %+v", saved)
	}

	// 修改基本信息不能丢模型列表或当前模型选择。
	if err := tt.Click("模型列表"); err != nil {
		t.Fatalf("切到模型列表失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("deepseek-chat"); !ok {
		t.Fatalf("修改供应商后模型列表应保留: %v", tt.Texts())
	}
}

// TestProviderMutationsPersistImmediately 守住取消化/保存按钮后的完整语义：
// 页内所有操作都不再等待页头保存——切换当前供应商、切换当前模型、删除模型、
// 新增模型与删除供应商都在操作确认/点击的当帧写回 App.Prefs 并落盘。
// 最后一个供应商不可删除，尝试删除时保持原配置并给出提示。
func TestProviderMutationsPersistImmediately(t *testing.T) {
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
		{
			ID: "backup", Name: "备用网关", Kind: "replay", Model: "replay-1",
			Models: []app.ModelSpec{{ID: "replay-1"}},
		},
	}
	a.Prefs.ActiveProvider = "deepseek"
	a.Prefs.ThinkingTags = []string{"low", "medium", "high"}
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1200, 860)
	tt.Frame()
	if err := tt.Click("老王"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("供应商"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "保存"); ok {
		t.Fatal("页头不应有保存按钮")
	}

	// 切换当前供应商：点按钮即生效。
	if err := tt.Click("备用网关"); err != nil {
		t.Fatalf("选择备用网关失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("设为当前供应商"); err != nil {
		t.Fatalf("设为当前供应商失败: %v", err)
	}
	tt.Frame()
	if a.Prefs.ActiveProvider != "backup" {
		t.Fatalf("设为当前供应商应立即生效: %q", a.Prefs.ActiveProvider)
	}

	// 回到 DeepSeek 的模型列表：点行切换当前模型，立即写回。
	if err := tt.Click("DeepSeek"); err != nil {
		t.Fatalf("选择 DeepSeek 失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("模型列表"); err != nil {
		t.Fatalf("切到模型列表失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("deepseek-reasoner"); err != nil {
		t.Fatalf("选择 deepseek-reasoner 行失败: %v", err)
	}
	tt.Frame()
	if a.Prefs.Providers[0].Model != "deepseek-reasoner" {
		t.Fatalf("点选模型行应立即切换当前模型: %q", a.Prefs.Providers[0].Model)
	}
	if err := tt.Click("deepseek-chat"); err != nil {
		t.Fatalf("选择 deepseek-chat 行失败: %v", err)
	}
	tt.Frame()
	if a.Prefs.Providers[0].Model != "deepseek-chat" {
		t.Fatalf("切回 deepseek-chat 应立即生效: %q", a.Prefs.Providers[0].Model)
	}

	// 删除当前模型：确认后立即从 Prefs 移除，当前模型回退到剩余的第一项。
	if err := tt.Click("删除模型"); err != nil {
		t.Fatalf("打开删除 DeepSeek 模型确认失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("确认删除模型失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	models := a.Prefs.Providers[0].Models
	if len(models) != 1 || models[0].ID != "deepseek-reasoner" {
		t.Fatalf("删除 deepseek-chat 应立即生效: %+v", models)
	}
	if a.Prefs.Providers[0].Model != "deepseek-reasoner" {
		t.Fatalf("删除当前模型后应回退到剩余模型: %q", a.Prefs.Providers[0].Model)
	}

	// 新增模型：确认后立即写入当前供应商的模型列表。
	if err := tt.Click("添加模型"); err != nil {
		t.Fatalf("打开添加模型失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	idInput, ok := tt.AccessByRole(mygoui.RoleTextField, "模型 ID")
	if !ok {
		t.Fatal("添加模型弹窗缺少模型 ID 输入框")
	}
	tt.ClickAt(idInput.Bounds.X+idInput.Bounds.W/2, idInput.Bounds.Y+idInput.Bounds.H/2)
	tt.Type("deepseek-new")
	tt.Frame()
	if err := tt.Click("保存模型"); err != nil {
		t.Fatalf("确认添加模型失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	models = a.Prefs.Providers[0].Models
	if len(models) != 2 || models[1].ID != "deepseek-new" {
		t.Fatalf("新增模型应在确认后立即写入 Prefs: %+v", models)
	}
	if _, ok := tt.Find("deepseek-new"); !ok {
		t.Fatalf("新增模型应立即出现在列表: %v", tt.Texts())
	}

	// 删除当前供应商（备用网关）：确认后立即移除，并把当前供应商回退到剩余项。
	if err := tt.Click("备用网关"); err != nil {
		t.Fatalf("选择备用网关失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("删除供应商"); err != nil {
		t.Fatalf("打开删除备用网关确认失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("确认删除供应商失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if len(a.Prefs.Providers) != 1 || a.Prefs.Providers[0].ID != "deepseek" {
		t.Fatalf("删除备用网关应立即生效: %+v", a.Prefs.Providers)
	}
	if a.Prefs.ActiveProvider != "deepseek" {
		t.Fatalf("删除当前供应商后应回退到剩余供应商: %q", a.Prefs.ActiveProvider)
	}
	if _, ok := tt.Find("备用网关"); ok {
		t.Fatal("已删除的备用网关不应继续显示")
	}

	// 只剩一个供应商时禁止删除：配置保持原样，并给出可见提示。
	if err := tt.Click("删除供应商"); err != nil {
		t.Fatalf("打开最后一个供应商的删除确认失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("确认删除最后一个供应商失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if len(a.Prefs.Providers) != 1 || a.Prefs.Providers[0].ID != "deepseek" {
		t.Fatalf("最后一个供应商不应被删除: %+v", a.Prefs.Providers)
	}
	if !tt.HasText("至少保留一个供应商") {
		t.Fatalf("删除最后一个供应商应给出提示: %v", tt.Texts())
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
	tt := hostui.NewTester(u.Root(), 980, 720)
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

	if _, ok := tt.AccessByRole(mygoui.RoleDialog, ""); ok {
		t.Fatal("打开模型页签时不应有模型弹窗")
	}
	if err := tt.Click("编辑模型"); err != nil {
		t.Fatalf("点编辑模型失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mygoui.RoleDialog, ""); !ok {
		t.Fatal("编辑模型应打开弹窗")
	}
	if !tt.HasText("保存后立即写入供应商配置；新启动的机器人进程才使用新参数，已运行进程不受影响。") {
		t.Fatalf("编辑模型弹窗应说明保存后立即生效: %v", tt.Texts())
	}
	if in, ok := tt.AccessByRole(mygoui.RoleTextField, "模型 ID"); !ok || in.Value != "deepseek-chat" {
		t.Fatalf("编辑模型弹窗应带出已有模型 ID: ok=%v value=%q", ok, in.Value)
	}
	shot(t, tt, "provider-model-edit-modal.png")

	// Esc 只关模型弹窗，底下的供应商页仍在。
	tt.Key(0, mygoui.KeyEscape)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mygoui.RoleDialog, ""); ok {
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
	if _, ok := tt.AccessByRole(mygoui.RoleDialog, ""); !ok {
		t.Fatal("添加模型也应打开弹窗")
	}
	if in, ok := tt.AccessByRole(mygoui.RoleTextField, "模型 ID"); !ok || in.Value != "" {
		t.Fatalf("添加模型弹窗的模型 ID 应为空: ok=%v value=%q", ok, in.Value)
	}
	if err := tt.Click("取消编辑"); err != nil {
		t.Fatalf("取消添加模型失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mygoui.RoleDialog, ""); ok {
		t.Fatal("取消添加后弹窗应关闭")
	}
}

// TestProviderPageSpacing 守住供应商页的两处对齐：
//   - 左栏的搜索框、添加按钮与列表选中项共用同一条左右对齐线；
//     components.Sidebar 已内置横向 12 DIP，外层不得再叠一层导致选中项变窄；
//   - 右栏详情顶部与左栏搜索行同高起始，不再贴着页头分隔线。
func TestProviderPageSpacing(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Providers = []app.Provider{{ID: "deepseek", Name: "DeepSeek", Kind: "openai", Endpoint: "https://api.deepseek.com", Models: []app.ModelSpec{{ID: "deepseek-chat"}}}}
	a.Prefs.ActiveProvider = "deepseek"
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1200, 860)
	tt.Frame()
	if err := tt.Click("老王"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("供应商"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	search, ok := tt.AccessByRole(mygoui.RoleTextField, "搜索供应商")
	if !ok {
		t.Fatal("找不到「搜索供应商」输入框")
	}
	add, ok := tt.AccessByRole(mygoui.RoleButton, "添加供应商")
	if !ok {
		t.Fatal("找不到「添加供应商」按钮")
	}
	row, ok := tt.AccessByRole(mygoui.RoleButton, "DeepSeek")
	if !ok {
		t.Fatal("找不到左侧 DeepSeek 供应商项")
	}
	modify, ok := tt.AccessByRole(mygoui.RoleButton, "修改供应商")
	if !ok {
		t.Fatal("找不到「修改供应商」按钮")
	}
	title, ok := tt.AccessByRole(mygoui.RoleText, "DeepSeek")
	if !ok {
		t.Fatal("找不到右侧 DeepSeek 详情标题")
	}
	if search.Bounds.X != row.Bounds.X {
		t.Fatalf("左栏搜索框与供应商项的左边距应一致: search=%+v row=%+v", search.Bounds, row.Bounds)
	}
	if add.Bounds.X+add.Bounds.W != row.Bounds.X+row.Bounds.W {
		t.Fatalf("供应商项底色右缘应与搜索行（含添加按钮）右缘一致: add=%+v row=%+v", add.Bounds, row.Bounds)
	}
	if modify.Bounds.Y != search.Bounds.Y || title.Bounds.Y != search.Bounds.Y {
		t.Fatalf("右栏详情应与左侧搜索行同高起始: search.Y=%.2f title.Y=%.2f modify.Y=%.2f", search.Bounds.Y, title.Bounds.Y, modify.Bounds.Y)
	}
	if title.Bounds.X <= row.Bounds.X+row.Bounds.W {
		t.Fatalf("右栏详情应位于分隔线右侧，不压进供应商列表: title=%+v row=%+v", title.Bounds, row.Bounds)
	}
}
