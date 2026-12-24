package bridge_test

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// mountSkillHelper 挂载 seam-tools + fs-local(临时工作区)+ skill-helper(TS)。
// cfg 可选:不给时用清单默认配置(不注入技能清单)。
// skillTestHome 是测试里的家目录约定:bats/21 与 teams/3 两处技能目录,
// 与生产 (BotSkillDir/TeamSkillDir) 同形,便于断言。
func skillTestHome(workspace string) string {
	return filepath.Join(workspace, "home")
}
func mountSkillHelper(t *testing.T, workspace string, cfg ...map[string]any) (*kernaltest.App, *tools.Registry) {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-tools", nil)
	mountBuiltin(t, app, "seam-fs", nil)
	// 作用域目录是宿主绝对路径,fs-local 需要一份只读白名单才读得到
	// (生产里由 applySkillScopes 注入,见 platform/host/cli)。
	// 插件技能目录同样在虚拟根之外:生产的 readRoots 里也含 <插件目录>/skills,
	// 测试用 fsReadRoots 补上这一段。
	home := skillTestHome(workspace)
	botSkills := filepath.Join(home, "bots", "21", "skills")
	teamSkills := filepath.Join(home, "teams", "3", "skills")
	readRoots := []string{
		filepath.Join(workspace, ".ada", "skills"),
		filepath.Join(workspace, "skills"),
		botSkills,
		teamSkills,
	}
	if len(cfg) > 0 {
		if extra, ok := cfg[0]["fsReadRoots"].([]string); ok {
			readRoots = append(readRoots, extra...)
		}
	}
	// 新建技能写绝对路径:可写白名单与只读对称,只给这两处技能目录
	// (生产里同样由 applySkillScopes 注入,见 ADR 0032)。
	mountBuiltin(t, app, "fs-local", map[string]any{
		"workspace": workspace,
		"readRoots": readRoots,
		"writeRoots": []string{
			filepath.Join(workspace, ".ada", "skills"),
			botSkills,
			teamSkills,
		},
	})

	manifest, err := plugin.Load("../../plugins/tool/skill-helper")
	if err != nil {
		t.Fatalf("读取 skill-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 skill-helper 失败: %v", err)
	}
	var conf map[string]any
	if len(cfg) > 0 {
		conf = cfg[0]
	}
	if conf == nil {
		conf = map[string]any{}
	}
	// fsReadRoots 只给 fs-local 用,不要漏进 skill-helper 的配置。
	delete(conf, "fsReadRoots")
	// 技能由宿主读好传进来(作用域目录是宿主绝对路径,ada:fs 只认虚拟根)。
	// 测试里按工作区推出来,与生产一致:workspace = <ws>/skills。
	if _, ok := conf["skillEntries"]; !ok {
		conf["skillEntries"] = readSkillEntries(t, "workspace", filepath.Join(workspace, ".ada", "skills"))
	}
	// scopeDirs 让插件每次调用都重扫盘(生产里由 applySkillScopes 注入):
	// 有了它,新建的技能不必等进程重启就能被 skill_list 看到。
	// bot 目录按生产的布局:<ws>/.ada/bot-skills/<机器人 id>。
	if _, ok := conf["scopeDirs"]; !ok {
		conf["scopeDirs"] = []map[string]any{
			{"scope": "bot", "dir": botSkills},
			{"scope": "team", "dir": teamSkills},
			{"scope": "workspace", "dir": filepath.Join(workspace, ".ada", "skills")},
		}
	}
	// 写入目标是绝对路径(技能这一层没有虚拟根):生产里由 applySkillScopes 注入,
	// 测试按工作区推出来,并让 fs-local 的可写白名单覆盖它。
	scaffold := filepath.Join(workspace, ".ada", "skills")
	if _, ok := conf["scaffoldWorkspace"]; !ok {
		conf["scaffoldWorkspace"] = scaffold
	}
	if _, ok := conf["scaffoldBot"]; !ok {
		conf["scaffoldBot"] = botSkills
	}
	if _, ok := conf["scaffoldTeam"]; !ok {
		conf["scaffoldTeam"] = teamSkills
	}
	f, err := mountPlugin(t, app, p, contract.NewConfig(conf))
	if err != nil {
		t.Fatalf("挂载 skill-helper 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("skill-helper 未就绪: %v", err)
	}
	raw, err := app.Root().Service("tools")
	if err != nil {
		t.Fatal(err)
	}
	return app, raw.(*tools.Registry)
}

// readSkillEntries 复刻宿主的装载:读一个作用域目录下所有技能的正文。
//
// 生产里这段在 platform/host/cli(readSkillDir),这里复刻一份是为了让插件测试
// 不依赖宿主适配器;两边的形状必须一致(scope/id/path/body)。
func readSkillEntries(t *testing.T, scope, dir string) []map[string]any {
	t.Helper()
	subs, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]map[string]any, 0, len(subs))
	for _, sub := range subs {
		if !sub.IsDir() {
			continue
		}
		var path string
		for _, name := range []string{"SKILL.md", "skill.md"} {
			cand := filepath.Join(dir, sub.Name(), name)
			if info, serr := os.Stat(cand); serr == nil && !info.IsDir() {
				path = cand
				break
			}
		}
		if path == "" {
			out = append(out, map[string]any{
				"scope": scope, "id": sub.Name(),
				"path": filepath.ToSlash(filepath.Join(dir, sub.Name())), "problem": "缺少 SKILL.md",
			})
			continue
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			t.Fatalf("读取技能失败: %v", rerr)
		}
		out = append(out, map[string]any{
			"scope": scope, "id": sub.Name(),
			"path": filepath.ToSlash(path), "body": string(data),
			"files": sideFiles(t, filepath.Join(dir, sub.Name())),
		})
	}
	return out
}

// sideFiles 列技能目录里的附带文件(相对技能目录),与宿主的实现同形。
func sideFiles(t *testing.T, dir string) []string {
	t.Helper()
	out := []string{}
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		if d.Name() == "SKILL.md" || d.Name() == "skill.md" {
			return nil
		}
		rel, rerr := filepath.Rel(dir, p)
		if rerr == nil {
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return out
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// skillWorkspace 造两个技能:一个完整(带 references/),一个缺 SKILL.md。
func skillWorkspace(t *testing.T) string {
	t.Helper()
	ws := t.TempDir()
	writeFile(t, filepath.Join(ws, ".ada", "skills", "demo", "SKILL.md"), `---
name: 演示技能
description: 演示如何列出与读取技能
version: 4.2.0
---
# 演示技能

步骤一:先看 references/note.md。
`)
	writeFile(t, filepath.Join(ws, ".ada", "skills", "demo", "references", "note.md"), "参考内容:先读这里。\n")
	writeFile(t, filepath.Join(ws, ".ada", "skills", "broken", "readme.txt"), "没有 SKILL.md\n")
	// 技能来源边车是宿主元数据,不应出现在清单/附带文件/可读文件里。
	writeFile(t, filepath.Join(ws, ".ada", "skills", "demo", ".ada-skill.json"), `{"origin":"retrospect"}`)
	return ws
}

// TestSkillHelperListAndShow 守住 list/show 的闭环:清单、过滤、正文、附带文件。
func TestSkillHelperListAndShow(t *testing.T) {
	ws := skillWorkspace(t)
	_, reg := mountSkillHelper(t, ws)

	res := pluginCall(t, reg, "skill_list", map[string]any{})
	text := resultText(res)
	if !strings.Contains(text, "演示技能 (workspace/demo)") || !strings.Contains(text, "演示如何列出与读取技能") {
		t.Fatalf("skill_list 缺少技能条目: %q", text)
	}
	if !strings.Contains(text, "broken") {
		t.Fatalf("缺 SKILL.md 的目录应出现在跳过说明里: %q", text)
	}

	res = pluginCall(t, reg, "skill_list", map[string]any{"query": "demo"})
	if got := resultText(res); !strings.Contains(got, "演示技能") {
		t.Fatalf("query 过滤失败: %q", got)
	}
	res = pluginCall(t, reg, "skill_list", map[string]any{"query": "不存在"})
	if got := resultText(res); !strings.Contains(got, "没有技能") {
		t.Fatalf("过滤为空时应给出提示: %q", got)
	}

	res = pluginCall(t, reg, "skill_show", map[string]any{"name": "demo"})
	text = resultText(res)
	if !strings.Contains(text, "技能: 演示技能 (workspace/demo)") || !strings.Contains(text, "描述: 演示如何列出与读取技能") ||
		!strings.Contains(text, "版本: 4.2.0") {
		t.Fatalf("skill_show 头部不对: %q", text)
	}
	if !strings.Contains(text, "步骤一:先看 references/note.md") {
		t.Fatalf("skill_show 缺少正文: %q", text)
	}
	if !strings.Contains(text, "附带文件: references/note.md") {
		t.Fatalf("skill_show 缺少附带文件列表: %q", text)
	}
	if strings.Contains(text, "name: 演示技能") {
		t.Fatalf("skill_show 不应重复输出 frontmatter: %q", text)
	}
	if strings.Contains(text, ".ada-skill.json") {
		t.Fatalf("skill_show 不应列出宿主元数据文件: %q", text)
	}

	// 读附带文件,支持二级目录。
	res = pluginCall(t, reg, "skill_show", map[string]any{"name": "演示技能", "file": "references/note.md"})
	if got := resultText(res); !strings.Contains(got, "参考内容") {
		t.Fatalf("读取附带文件失败: %q", got)
	}
}

// TestSkillHelperErrors 守住错误路径:未知技能、越界文件、空工作区。
func TestSkillHelperErrors(t *testing.T) {
	ws := skillWorkspace(t)
	_, reg := mountSkillHelper(t, ws)

	callSkillExpectError(t, reg, "skill_show", map[string]any{"name": "不存在"}, "可用技能")

	callSkillExpectError(t, reg, "skill_show", map[string]any{"name": "demo", "file": "../secret.txt"}, "相对路径")
	callSkillExpectError(t, reg, "skill_show", map[string]any{"name": "demo", "file": ".ada-skill.json"}, "元数据")

	_, empty := mountSkillHelper(t, t.TempDir())
	res := pluginCall(t, empty, "skill_list", map[string]any{})
	if got := resultText(res); !strings.Contains(got, "没有技能") {
		t.Fatalf("空工作区应提示没有技能: %q", got)
	}
}

// TestSkillHelperScaffold 守住生成:创建目录与 SKILL.md、不覆盖、生成后可被 list 看到。
func TestSkillHelperScaffold(t *testing.T) {
	ws := t.TempDir()
	_, reg := mountSkillHelper(t, ws)

	res := pluginCall(t, reg, "skill_scaffold", map[string]any{
		"name": "PDF tools", "description": "处理 PDF 时使用", "version": "2.0.0",
	})
	text := resultText(res)
	if !strings.Contains(text, "已创建技能") {
		t.Fatalf("生成结果不对: %q", text)
	}
	path := filepath.Join(ws, ".ada", "skills", "pdf-tools", "SKILL.md")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("SKILL.md 没有落盘: %v", err)
	}
	if !strings.Contains(string(raw), "name: PDF tools") || !strings.Contains(string(raw), "description: 处理 PDF 时使用") ||
		!strings.Contains(string(raw), "version: 2.0.0") {
		t.Fatalf("SKILL.md 头部不对: %s", raw)
	}

	// 新技能当场就要可见:清单不能停在装配期快照上,否则用户在会话里建完
	// 技能会发现 skill_list 说「没有」——这正是「建了却看不到」的来源。
	res = pluginCall(t, reg, "skill_list", map[string]any{})
	if got := resultText(res); !strings.Contains(got, "PDF tools (workspace/pdf-tools)") {
		t.Fatalf("同一次装配内 list 应立刻看到新技能: %q", got)
	}

	res = pluginCall(t, reg, "skill_show", map[string]any{"name": "workspace/pdf-tools"})
	if got := resultText(res); !strings.Contains(got, "描述: 处理 PDF 时使用") {
		t.Fatalf("生成后 show 读不到描述: %q", got)
	}
	if got := resultText(res); !strings.Contains(got, "版本: 2.0.0") {
		t.Fatalf("生成后 show 读不到版本: %q", got)
	}

	callSkillExpectError(t, reg, "skill_scaffold", map[string]any{"name": "PDF tools"}, "已存在")
}

// TestSkillHelperScaffoldBotScope 守住「只给当前机器人」与「给整个项目组」:
// 技能落在**家目录**(bot 进 bots/<id>/skills、team 进 teams/<id>/skills),
// id 带 bot/ 与 team/ 前缀,项目作用域看不到它们。
func TestSkillHelperScaffoldBotScope(t *testing.T) {
	ws := t.TempDir()
	_, reg := mountSkillHelper(t, ws)
	home := skillTestHome(ws)

	res := pluginCall(t, reg, "skill_scaffold", map[string]any{
		"name": "机器人专用", "id": "bot-only", "description": "只给开发助手", "scope": "bot",
	})
	if got := resultText(res); !strings.Contains(got, "bot/bot-only") {
		t.Fatalf("bot 作用域创建结果不对: %q", got)
	}
	path := filepath.Join(home, "bots", "21", "skills", "bot-only", "SKILL.md")
	if _, err := os.ReadFile(path); err != nil {
		t.Fatalf("bot 私有技能没有落到家目录 skills/: %v", err)
	}

	res = pluginCall(t, reg, "skill_list", map[string]any{"query": "机器人专用"})
	if got := resultText(res); !strings.Contains(got, "bot/bot-only") {
		t.Fatalf("bot 作用域技能应出现在清单里: %q", got)
	}

	// team 作用域:写组家目录,组里所有成员共享。
	pluginCall(t, reg, "skill_scaffold", map[string]any{
		"name": "组共享", "id": "team-only", "scope": "team",
	})
	teamPath := filepath.Join(home, "teams", "3", "skills", "team-only", "SKILL.md")
	if _, err := os.ReadFile(teamPath); err != nil {
		t.Fatalf("team 技能应写进组家目录: %v", err)
	}

	// 不可写时只报错,不偷偷写到项目作用域。
	_, noWrite := mountSkillHelper(t, ws, map[string]any{"scaffoldBot": "", "scaffoldTeam": ""})
	callSkillExpectError(t, noWrite, "skill_scaffold", map[string]any{"name": "x", "scope": "bot"}, "不可写")
	callSkillExpectError(t, noWrite, "skill_scaffold", map[string]any{"name": "y", "scope": "team"}, "不可写")
}

// TestSkillHelperAutoInject 守住 autoInject:打开后每轮请求都带技能清单,
// 关闭时保持原样;清单里已有标记时不重复注入。
func TestSkillHelperAutoInject(t *testing.T) {
	ws := skillWorkspace(t)
	app, _ := mountSkillHelper(t, ws, map[string]any{"autoInject": true, "maxDescRune": 60})

	request := func(extra ...llm.Message) *llm.Request {
		msgs := []llm.Message{
			{Role: llm.RoleSystem, Content: []llm.Block{{Kind: llm.BlockText, Text: "你是助手"}}},
			{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "看看 github 榜单"}}},
		}
		msgs = append(msgs, extra...)
		return &llm.Request{Model: "replay", Messages: msgs}
	}

	got, err := app.Root().Waterfall(context.Background(), llm.EventRequest, request())
	if err != nil {
		t.Fatalf("waterfall 失败: %v", err)
	}
	req, ok := got.(*llm.Request)
	if !ok {
		t.Fatalf("返回值应还原成 *llm.Request,实际 %T", got)
	}
	if len(req.Messages) != 3 {
		t.Fatalf("应注入 1 条技能清单,实际 %d 条: %+v", len(req.Messages), req.Messages)
	}
	injected := req.Messages[1]
	if injected.Role != llm.RoleSystem {
		t.Fatalf("注入消息应是 system: %+v", injected)
	}
	text := injected.Text()
	if !strings.Contains(text, "【可用技能】") || !strings.Contains(text, "演示技能 (workspace/demo)") {
		t.Fatalf("清单缺少技能条目: %q", text)
	}
	if !strings.Contains(text, "演示如何列出与读取技能") {
		t.Fatalf("清单应带一行描述: %q", text)
	}

	// 已有标记:同一请求被重复派发时不重复插入。
	already := request(llm.Message{
		Role:    llm.RoleSystem,
		Content: []llm.Block{{Kind: llm.BlockText, Text: "【可用技能】\n(旧清单)"}},
	})
	got, err = app.Root().Waterfall(context.Background(), llm.EventRequest, already)
	if err != nil {
		t.Fatalf("waterfall 失败: %v", err)
	}
	if n := len(got.(*llm.Request).Messages); n != 3 {
		t.Fatalf("已带清单时不应重复注入,实际 %d 条", n)
	}

	// 关闭 autoInject:不加消息。
	appOff, _ := mountSkillHelper(t, ws)
	got, err = appOff.Root().Waterfall(context.Background(), llm.EventRequest, request())
	if err != nil {
		t.Fatalf("waterfall 失败: %v", err)
	}
	if n := len(got.(*llm.Request).Messages); n != 2 {
		t.Fatalf("未开 autoInject 时不应注入,实际 %d 条", n)
	}
}

func callSkillExpectError(t *testing.T, reg *tools.Registry, name string, args map[string]any, want string) {
	t.Helper()
	res := pluginCall(t, reg, name, args)
	if res.Status != tools.StatusError {
		t.Fatalf("%s 应返回 error 状态,实际 %q: %q", name, res.Status, resultText(res))
	}
	if !strings.Contains(resultText(res), want) {
		t.Fatalf("%s 错误信息缺少 %q: %q", name, want, resultText(res))
	}
}
