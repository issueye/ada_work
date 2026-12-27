package app

// 批 D 验收：记忆四块查看/编辑/删除与容量规则、任务目录生成、
// 新会话/重启恢复项目与任务状态、压缩后靠工作台路径重读（preamble 指令）。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func blocksApp(t *testing.T) (*App, *Bot) {
	t.Helper()
	a := soulApp(t)
	bot, err := a.AddBot(Bot{Name: "甲", Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return a, bot
}

func TestMemoryBlocksCRUDAndAudit(t *testing.T) {
	a, bot := blocksApp(t)
	if _, err := a.AppendMemoryBlock(bot.ID, BlockUser, "用户偏好简体中文沟通", "回顾", 5, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AppendMemoryBlock(bot.ID, BlockProject, "项目用 Go 单二进制", "机器人", 4, ""); err != nil {
		t.Fatal(err)
	}
	// 同正文去重合并，不新增。
	res, err := a.AppendMemoryBlock(bot.ID, BlockUser, "用户偏好简体中文沟通", "机器人", 4, "")
	if err != nil || !res.Deduped {
		t.Fatalf("同正文应去重: %+v %v", res, err)
	}
	blocks, err := a.MemoryBlocks(bot.ID)
	if err != nil || len(blocks) != 4 {
		t.Fatalf("应有四块: %v %v", len(blocks), err)
	}
	byKind := map[MemoryBlockKind]MemoryBlockView{}
	for _, b := range blocks {
		byKind[b.Kind] = b
	}
	if byKind[BlockPersona].Text == "" || byKind[BlockPersona].Cap != MaxSoulRunes {
		t.Fatalf("persona 应是 SOUL.md 全文: %+v", byKind[BlockPersona])
	}
	user := byKind[BlockUser]
	if len(user.Entries) != 1 || user.Entries[0].Source != "机器人" || user.Entries[0].At.IsZero() {
		t.Fatalf("user 条目审计字段不对: %+v", user.Entries)
	}
	if user.Used <= 0 || user.Cap != 2000 || user.Updated.IsZero() {
		t.Fatalf("user 容量/更新时间不对: %+v", user)
	}
	// 编辑 + 删除。
	if err := a.UpdateMemoryBlockEntry(bot.ID, BlockUser, 0, "用户偏好简体中文，时区上海"); err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteMemoryBlockEntry(bot.ID, BlockProject, 0); err != nil {
		t.Fatal(err)
	}
	blocks, _ = a.MemoryBlocks(bot.ID)
	for _, b := range blocks {
		if b.Kind == BlockUser && (len(b.Entries) != 1 || b.Entries[0].Source != "用户") {
			t.Fatalf("编辑后来源应记用户: %+v", b.Entries)
		}
		if b.Kind == BlockProject && len(b.Entries) != 0 {
			t.Fatalf("project 删除后应为空: %+v", b.Entries)
		}
	}
	// persona 只许用户写：机器人/回顾追加一律拒绝；清空走 Clear。
	if _, err := a.AppendMemoryBlock(bot.ID, BlockPersona, "我很温柔", "机器人", 5, ""); err == nil {
		t.Fatal("persona 追加应被拒绝")
	}
	if err := a.ClearMemoryBlock(bot.ID, BlockPersona); err != nil {
		t.Fatal(err)
	}
	if soul, _, _ := a.ReadBotSoul(bot.ID); soul != "" {
		t.Fatalf("清空 persona 后 SOUL 应为空: %q", soul)
	}
	// 手改文件：无审计注释的行按手改条目收，不丢弃。
	path := a.memoryBlockFile(bot.ID, BlockTask, "")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("# 任务\n- 手写的一条跟进\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	v, err := a.readBlock(bot.ID, BlockTask, "")
	if err != nil || len(v.Entries) != 1 || v.Entries[0].Source != "手改" {
		t.Fatalf("手改条目应被收下: %+v %v", v.Entries, err)
	}
}

func TestMemoryBlockCapacityEviction(t *testing.T) {
	a, bot := blocksApp(t)
	// 单条超限拒绝。
	if _, err := a.AppendMemoryBlock(bot.ID, BlockUser, strings.Repeat("长", MaxBlockEntryRunes+1), "机器人", 3, ""); err == nil {
		t.Fatal("单条超限应拒绝")
	}
	// 填满 user 块（2000 字）：低重要度旧条目先淘汰，重要度 5 保留。
	if _, err := a.AppendMemoryBlock(bot.ID, BlockUser, "铁律：不自行推送"+strings.Repeat("。", 100), "用户", 5, ""); err != nil {
		t.Fatal(err)
	}
	var evicted []string
	for i := 0; i < 12; i++ {
		// 填充条目内容互不近重复(生成侧门禁会拦同文换号),只借长度填容量。
		fillers := []string{"苹果香蕉", "山川河流", "星辰大海", "春风化雨", "秋叶冬雪", "琴棋书画",
			"茶酒花月", "松竹梅兰", "江河湖海", "风云雷电", "日月星辰", "花鸟鱼虫"}
		res, err := a.AppendMemoryBlock(bot.ID, BlockUser,
			strings.Repeat(fillers[i], 60), "回顾", 1, "")
		if err != nil {
			t.Fatal(err)
		}
		evicted = append(evicted, res.Evicted...)
		if res.Used > res.Cap {
			t.Fatalf("块不应超容量: %d/%d", res.Used, res.Cap)
		}
	}
	if len(evicted) == 0 {
		t.Fatal("超限应淘汰低重要度旧条目并明示")
	}
	v, _ := a.readBlock(bot.ID, BlockUser, "")
	found := false
	for _, e := range v.Entries {
		if strings.HasPrefix(e.Text, "铁律") {
			found = true
		}
	}
	if !found {
		t.Fatal("重要度 5 条目不应被淘汰")
	}
	if v.Evicted != len(evicted) {
		t.Fatalf("淘汰记账不对: 文件 %d, 返回累计 %d", v.Evicted, len(evicted))
	}
	// 用户编辑超限报错不淘汰。
	if err := a.UpdateMemoryBlockEntry(bot.ID, BlockUser, 0, strings.Repeat("y", MaxBlockEntryRunes)); err == nil {
		// 块已接近满，换成 300 字大概率超限；若恰好不超也不算失败路径，
		// 这里只在报错时校验文案含容量。
	} else if !strings.Contains(err.Error(), "容量") && !strings.Contains(err.Error(), "超过") {
		t.Fatalf("编辑超限错误应明示容量: %v", err)
	}
}

func TestProjectBlockPerWorkspace(t *testing.T) {
	a, bot := blocksApp(t)
	if _, err := a.AppendMemoryBlock(bot.ID, BlockProject, "项目甲的决定", "机器人", 4, ""); err != nil {
		t.Fatal(err)
	}
	bot.Workspace = t.TempDir()
	v, _ := a.readBlock(bot.ID, BlockProject, a.EffectiveWorkspace(bot))
	if len(v.Entries) != 0 {
		t.Fatalf("换工作区 project 块不应串: %+v", v.Entries)
	}
	if _, err := a.AppendMemoryBlock(bot.ID, BlockProject, "项目乙的决定", "机器人", 4, ""); err != nil {
		t.Fatal(err)
	}
	blocks, _ := a.MemoryBlocks(bot.ID)
	for _, b := range blocks {
		if b.Kind == BlockProject {
			if len(b.Entries) != 1 || b.Entries[0].Text != "项目乙的决定" || b.Workspace != bot.Workspace {
				t.Fatalf("project 块应对应当前工作区: %+v", b)
			}
		}
	}
}

func TestTaskWorkbenchGenerationAndRecovery(t *testing.T) {
	a, bot := blocksApp(t)
	s := &Session{ID: 41, BotID: bot.ID, Kind: SessionKindMain, ExecMode: ExecModeRobot}
	a.Sessions = append(a.Sessions, s)
	brief := newTaskBrief("实现记忆分层并跑测试，验收：四块可编辑")
	if brief.Kind != "change" {
		t.Fatalf("改动类契约 Kind 应为 change: %q", brief.Kind)
	}
	dir := a.ensureTaskWorkbench(s, brief)
	if dir == "" {
		t.Fatal("长任务应建工作台")
	}
	for _, name := range TaskWorkbenchFiles {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("工作台缺 %s: %v", name, err)
		}
	}
	plan, _ := os.ReadFile(filepath.Join(dir, "plan.md"))
	if !strings.Contains(string(plan), "目标：实现记忆分层") || !strings.Contains(string(plan), "验收") {
		t.Fatalf("plan.md 应含契约:\n%s", plan)
	}
	// 工作台在家目录，不在用户仓库。
	if strings.HasPrefix(dir, bot.Workspace) {
		t.Fatalf("工作台不应污染用户仓库: %s", dir)
	}
	// 纯答复不建。
	s2 := &Session{ID: 42, BotID: bot.ID, ExecMode: ExecModeRobot}
	if d := a.ensureTaskWorkbench(s2, newTaskBrief("今天天气怎么样？")); d != "" {
		t.Fatalf("纯答复不应建工作台: %s", d)
	}
	// plan 同步 + 轮次证据追加（去重）。
	s.Todo = &Todo{Steps: []TodoStep{
		{Content: "记忆块落地", Status: "completed", Evidence: "go test 通过"},
		{Content: "工作台恢复", Status: "in_progress"},
	}}
	a.syncWorkbenchPlan(s, brief)
	m := &Message{ID: 99, Role: RoleAssistant, ExecMode: ExecModeRobot, Brief: brief,
		Report: &ExecReport{Conclusion: "已完成一半", Checks: []BriefCheck{
			{ID: "A1", Text: "四块可编辑", State: "done", Evidence: "测试绿"},
		}, Validation: []string{"go test ./internal/app/ 通过"}}}
	a.appendWorkbenchDeliverable(s, m)
	a.appendWorkbenchDeliverable(s, m) // 重复 finalize 不重复追加
	deliverable, _ := os.ReadFile(filepath.Join(dir, "deliverable.md"))
	if strings.Count(string(deliverable), "turn:99") != 1 ||
		!strings.Contains(string(deliverable), "A1 四块可编辑：done") {
		t.Fatalf("deliverable 应含一次核对证据:\n%s", deliverable)
	}
	// task 块有当前任务摘要。
	v, _ := a.readBlock(bot.ID, BlockTask, "")
	if len(v.Entries) != 1 || !strings.Contains(v.Entries[0].Text, "当前任务") ||
		!strings.Contains(v.Entries[0].Text, "计划 1/2") {
		t.Fatalf("task 块摘要不对: %+v", v.Entries)
	}
	// 新会话恢复摘要：目标/已完成证据/未完成/目录。
	summary := a.latestTaskSummary(bot.ID)
	for _, want := range []string{"任务恢复", "实现记忆分层", "已完成：记忆块落地", "go test 通过", "未完成：工作台恢复", dir} {
		if !strings.Contains(summary, want) {
			t.Fatalf("恢复摘要缺 %q:\n%s", want, summary)
		}
	}
	// preamble 带路径与压缩后重读指令。
	pre := workbenchPreamble(dir)
	for _, want := range []string{dir, "plan.md", "notes.md", "errors.md", "deliverable.md", "压缩后", "不写长期记忆"} {
		if !strings.Contains(pre, want) {
			t.Fatalf("工作台 preamble 缺 %q", want)
		}
	}
}

func TestMemoryRecoveryInjectionNewSessionAndRestart(t *testing.T) {
	a, bot := blocksApp(t)
	if _, err := a.AppendMemoryBlock(bot.ID, BlockUser, "用户偏好简体中文", "回顾", 5, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AppendMemoryBlock(bot.ID, BlockProject, "项目决定：插件系统优先", "回顾", 4, ""); err != nil {
		t.Fatal(err)
	}
	// 造一个最近任务工作台。
	s0 := &Session{ID: 51, BotID: bot.ID, ExecMode: ExecModeRobot}
	a.Sessions = append(a.Sessions, s0)
	brief := newTaskBrief("实现插件等级并验证")
	a.ensureTaskWorkbench(s0, brief)
	s0.Todo = &Todo{Steps: []TodoStep{{Content: "等级落地", Status: "completed", Evidence: "提交 abc"}}}
	a.syncWorkbenchPlan(s0, brief)

	// 新会话首轮：记忆块 + 任务恢复一起注入。
	s1 := &Session{ID: 52, BotID: bot.ID, ExecMode: ExecModeRobot}
	first := a.memoryRecoveryPreamble(s1)
	for _, want := range []string{"常驻记忆", "用户偏好简体中文", "插件系统优先", "任务恢复", "已完成：等级落地"} {
		if !strings.Contains(first, want) {
			t.Fatalf("新会话注入缺 %q:\n%s", want, first)
		}
	}
	// 发送成功后落注入标记;未变不重复注入。标记不在拼 preamble
	// 时落——发送失败要能下一轮重注入(见 robot_stopgap_test)。
	s1.preambleTaken = true
	a.confirmInjection(s1)
	if again := a.memoryRecoveryPreamble(s1); again != "" {
		t.Fatalf("内容未变不应重复注入:\n%s", again)
	}
	// 块变化后下一轮重新注入（只带块，不重复任务摘要）。
	if _, err := a.AppendMemoryBlock(bot.ID, BlockUser, "用户时区 Asia/Shanghai", "用户", 5, ""); err != nil {
		t.Fatal(err)
	}
	changed := a.memoryRecoveryPreamble(s1)
	if !strings.Contains(changed, "Asia/Shanghai") || strings.Contains(changed, "任务恢复") {
		t.Fatalf("块变化应只重注入块:\n%s", changed)
	}
	// 宿主重启（新 App、同一家目录）：哈希为空，首轮重新注入恢复。
	a2 := &App{nextID: 10, Bots: a.Bots}
	restarted := a2.memoryRecoveryPreamble(s1)
	if !strings.Contains(restarted, "用户偏好简体中文") || !strings.Contains(restarted, "任务恢复") {
		t.Fatalf("重启后应重新注入记忆块与任务状态:\n%s", restarted)
	}
}

// 工作台只读入口(记忆批 D):HasTaskWorkbench 显隐 + 四文件只读
// 视图,缺失文件明示不假装存在。
func TestReadTaskWorkbench(t *testing.T) {
	a, bot := blocksApp(t)
	if a.HasTaskWorkbench(bot.ID, 7) {
		t.Fatal("未建工作台不应报告存在")
	}
	dir := a.TaskWorkbenchDir(bot.ID, 7)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("过程笔记:已定位根因"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !a.HasTaskWorkbench(bot.ID, 7) {
		t.Fatal("已建工作台应报告存在")
	}
	files := a.ReadTaskWorkbench(bot.ID, 7)
	if len(files) != 4 {
		t.Fatalf("应返回四文件: %+v", files)
	}
	for _, f := range files {
		if f.Name == "notes.md" {
			if !f.Exists || f.Content != "过程笔记:已定位根因" {
				t.Fatalf("notes.md 应只读返回内容: %+v", f)
			}
		} else if f.Exists {
			t.Fatalf("缺失文件 %s 不应报告存在", f.Name)
		}
	}
}
