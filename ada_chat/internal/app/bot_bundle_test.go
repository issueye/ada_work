package app

// 机器人导出/导入的行为矩阵:round-trip、敏感信息不导出、越界条目拒绝。
//
// v2 起机器人包 = 家目录(技能/记忆/任务清单),项目目录不进包。

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// bundleManifest 造一份最小可用的清单。
func bundleManifest(name string) map[string]any {
	return map[string]any{
		"format":  BundleFormat,
		"version": BundleVersion,
		"bot":     map[string]any{"name": name},
	}
}

// writeRawBundle 直接写一个 zip,用来造正常路径之外的各种包。
func writeRawBundle(t *testing.T, path string, manifest map[string]any, entries map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(w).Encode(manifest); err != nil {
		t.Fatal(err)
	}
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// zipNames 返回包里的全部条目名。
func zipNames(t *testing.T, path string) map[string]bool {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = zr.Close() }()
	out := make(map[string]bool, len(zr.File))
	for _, f := range zr.File {
		out[f.Name] = true
	}
	return out
}

// TestBotBundleRoundTrip 守住导出→导入:资料、技能、记忆、任务清单都回来,
// 环境变量(可能含密钥)与 MCP 配置不进包;导入落在新的家目录。
func TestBotBundleRoundTrip(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "cfg", "state.json")
	withStatePath(t, stateFile)

	a := &App{Engine: &queueEngine{}}
	bot, err := a.AddBot(Bot{
		Name: "甲", Workspace: t.TempDir(), Instruction: "按步骤来",
		Permission: PermissionReadOnly, Model: "m1", Thinking: "high",
		Icon: "robot", Color: "#123456",
		Env: map[string]string{"ADA_SECRET_KEY": "sk-should-not-export"},
	})
	if err != nil {
		t.Fatalf("AddBot: %v", err)
	}

	// 家目录里的内容才是机器人包的内容:技能、记忆、任务清单。
	home := a.BotHome(bot.ID)
	writeSkill(t, filepath.Join(home, "skills", "alpha"), "---\nname: Alpha\ndescription: 第一条技能\n---")
	writeSkill(t, filepath.Join(home, "skills", "beta"), "---\nname: Beta\n---")
	// 不是技能目录(没有 SKILL.md)不应计进技能数,但文件本身会随家目录进包。
	plain := filepath.Join(home, "skills", "notes")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plain, "x.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// MCP 配置可能含 token:家目录里有,但不进包。
	if err := os.WriteFile(a.BotMCPFile(bot.ID), []byte(`{"servers":{"s":{"env":{"TOKEN":"t"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	memory := `{"version":1,"records":[{"id":"m1","text":"用户偏好深色"}]}`
	if err := os.WriteFile(a.BotMemoryFile(bot.ID), []byte(memory), 0o600); err != nil {
		t.Fatal(err)
	}
	tasks := `[{"id":1,"title":"跑测试","status":"open"}]`
	if err := os.WriteFile(a.BotTasksFile(bot.ID), []byte(tasks), 0o600); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(t.TempDir(), "甲.adabot")
	man, err := a.ExportBot(bot.ID, dst)
	if err != nil {
		t.Fatalf("ExportBot: %v", err)
	}
	if man.Bot.Name != "甲" || man.Bot.Permission != PermissionReadOnly || man.Bot.Model != "m1" || man.Bot.Thinking != "high" {
		t.Fatalf("清单资料不对: %+v", man.Bot)
	}
	if man.Skills != 2 {
		t.Fatalf("技能数应为 2,实际 %d", man.Skills)
	}
	if man.MemorySize != int64(len(memory)) {
		t.Fatalf("记忆大小 = %d, want %d", man.MemorySize, len(memory))
	}

	names := zipNames(t, dst)
	for _, want := range []string{
		"manifest.json", "files/data/memory.json", "files/data/tasks.json",
		"files/skills/alpha/SKILL.md", "files/skills/beta/SKILL.md",
	} {
		if !names[want] {
			t.Fatalf("包里缺少 %s: %v", want, names)
		}
	}
	if names["files/data/mcp.json"] {
		t.Fatalf("MCP 配置可能含 token,不该进包: %v", names)
	}
	// 密钥不能出现在包里(清单与条目都是明文之前先解压检查)。
	zr, err := zip.OpenReader(dst)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(rc)
		_ = rc.Close()
		if strings.Contains(string(body), "sk-should-not-export") {
			t.Fatalf("密钥泄漏到 %s", f.Name)
		}
	}
	_ = zr.Close()

	// 导入:同名机器人自动加序号,Env 不还原,家目录是新的(按新 id)。
	imported, err := a.ImportBot(dst)
	if err != nil {
		t.Fatalf("ImportBot: %v", err)
	}
	if imported.Name != "甲 2" {
		t.Fatalf("重名导入应加序号,得到 %q", imported.Name)
	}
	if imported.Instruction != "按步骤来" || imported.Permission != PermissionReadOnly ||
		imported.Model != "m1" || imported.Thinking != "high" || imported.Icon != "robot" || imported.Color != "#123456" {
		t.Fatalf("导入的资料不对: %+v", imported)
	}
	if len(imported.Env) != 0 {
		t.Fatalf("环境变量不应随包导入: %+v", imported.Env)
	}
	if imported.Workspace == bot.Workspace {
		t.Fatal("导入不应复用原项目目录")
	}
	root := filepath.Join(filepath.Dir(stateFile), "bots")
	if !strings.HasPrefix(imported.Workspace, root) {
		t.Fatalf("导入的项目目录应落在 %s 下,得到 %s", root, imported.Workspace)
	}

	importedHome := a.BotHome(imported.ID)
	if got, err := os.ReadFile(a.BotMemoryFile(imported.ID)); err != nil || string(got) != memory {
		t.Fatalf("记忆没有还原: %v %q", err, got)
	}
	for _, rel := range []string{"skills/alpha/SKILL.md", "skills/beta/SKILL.md"} {
		if _, err := os.Stat(filepath.Join(importedHome, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("技能没有还原(%s): %v", rel, err)
		}
	}
	if got, err := os.ReadFile(a.BotTasksFile(imported.ID)); err != nil || string(got) != tasks {
		t.Fatalf("任务清单没有还原: %v %q", err, got)
	}

	// 同一个包再导一次:名字继续加序号,家目录与项目目录都不会撞车。
	again, err := a.ImportBot(dst)
	if err != nil {
		t.Fatalf("第二次 ImportBot: %v", err)
	}
	if again.Name != "甲 3" {
		t.Fatalf("第二次导入应继续加序号,得到 %q", again.Name)
	}
	if again.Workspace == imported.Workspace || !strings.HasSuffix(again.Workspace, "-2") {
		t.Fatalf("第二次导入应使用新的项目目录,得到 %s", again.Workspace)
	}
	if a.BotHome(again.ID) == importedHome {
		t.Fatal("两次导入的家目录不能相同")
	}
}

// TestBotBundleRejectsUnsafeEntries 守住解压边界:越界/绝对/带盘符的条目一律拒绝,
// 且不留下任何越界文件。
func TestBotBundleRejectsUnsafeEntries(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	cases := map[string]string{
		"上级目录":  "files/../evil.txt",
		"深层上级":  "files/a/../../evil.txt",
		"绝对路径":  "files//etc/passwd",
		"盘符":    "files/C:/evil.txt",
		"反斜杠":   "files/..\\evil.txt",
		"不在前缀下": "evil.txt",
	}
	for name, entry := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "bad.adabot")
			writeRawBundle(t, src, bundleManifest("坏包"), map[string]string{entry: "boom"})
			a := &App{Engine: &queueEngine{}}
			if _, err := a.ImportBot(src); err == nil {
				t.Fatalf("条目 %q 应被拒绝", entry)
			}
			if _, err := os.Stat(filepath.Join(dir, "evil.txt")); err == nil {
				t.Fatal("越界文件被写出来了")
			}
			if _, err := os.Stat(filepath.Join(dir, "..", "evil.txt")); err == nil {
				t.Fatal("越界文件被写到了上一层")
			}
		})
	}
}

// TestBotBundleRejectsUnknownFormat 守住格式标记与版本。
func TestBotBundleRejectsUnknownFormat(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	dir := t.TempDir()
	cases := map[string]map[string]any{
		"未知格式": {"format": "other", "version": 2, "bot": map[string]any{"name": "x"}},
		"未知版本": {"format": BundleFormat, "version": 99, "bot": map[string]any{"name": "x"}},
		"旧版本":  {"format": BundleFormat, "version": 1, "bot": map[string]any{"name": "x"}},
	}
	for name, man := range cases {
		t.Run(name, func(t *testing.T) {
			src := filepath.Join(dir, name+".adabot")
			writeRawBundle(t, src, man, map[string]string{"files/skills/a/SKILL.md": "x"})
			a := &App{Engine: &queueEngine{}}
			if _, err := a.ImportBot(src); err == nil {
				t.Fatal("不认识的包应被拒绝")
			}
		})
	}
	// 缺清单的普通 zip 也一样拒绝。
	src := filepath.Join(dir, "plain.zip")
	f, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("files/skills/a/SKILL.md")
	_, _ = io.WriteString(w, "x")
	_ = zw.Close()
	_ = f.Close()
	a := &App{Engine: &queueEngine{}}
	if _, err := a.ImportBot(src); err == nil {
		t.Fatal("没有 manifest.json 的 zip 应被拒绝")
	}
}

// TestBotBundleImportUsesBotRoot 守住「机器人根目录」偏好:导入的**项目目录**建在它下面,
// 家目录则按新机器人 id 落在默认根。
func TestBotBundleImportUsesBotRoot(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	root := filepath.Join(t.TempDir(), "runtime-bots")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	a := &App{Engine: &queueEngine{}}
	a.Prefs.BotRoot = root
	src := filepath.Join(t.TempDir(), "远端.adabot")
	writeRawBundle(t, src, bundleManifest("远端"), map[string]string{
		"files/data/memory.json": `{"records":[]}`,
	})
	bot, err := a.ImportBot(src)
	if err != nil {
		t.Fatalf("ImportBot: %v", err)
	}
	if filepath.Dir(bot.Workspace) != root {
		t.Fatalf("导入的项目目录应落在根目录 %s 下,得到 %s", root, bot.Workspace)
	}
	if _, err := os.Stat(a.BotMemoryFile(bot.ID)); err != nil {
		t.Fatalf("记忆应写进家目录: %v", err)
	}
	again, err := a.ImportBot(src)
	if err != nil {
		t.Fatalf("第二次 ImportBot: %v", err)
	}
	if filepath.Dir(again.Workspace) != root || again.Workspace == bot.Workspace {
		t.Fatalf("第二次导入应仍在根目录下换个目录,得到 %s", again.Workspace)
	}
}

// TestBotBundleImportRejectsRelativeRoot 守住根目录必须是绝对路径:相对路径会被
// 宿主进程的 cwd 解析,导入后项目目录落在哪里不可预期。
func TestBotBundleImportRejectsRelativeRoot(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	a := &App{Engine: &queueEngine{}}
	a.Prefs.BotRoot = "bots-root"
	src := filepath.Join(t.TempDir(), "相对.adabot")
	writeRawBundle(t, src, bundleManifest("相对"), map[string]string{"files/skills/a/SKILL.md": "x"})
	if _, err := a.ImportBot(src); err == nil {
		t.Fatal("相对路径的机器人根目录应被拒绝")
	}
	if len(a.Bots) != 0 {
		t.Fatalf("失败的导入不应留下机器人: %d", len(a.Bots))
	}
}

// TestBotBundleExportEmptyHome 守住空家目录:没有技能/记忆也能导出(只有清单),
// 而不是报「没有工作目录」——家目录与工作区解绑之后,它总会有一个。
func TestBotBundleExportEmptyHome(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	a := &App{Engine: &queueEngine{}}
	a.Bots = []*Bot{{ID: 1, Name: "无目录"}}
	dst := filepath.Join(t.TempDir(), "x.adabot")
	man, err := a.ExportBot(1, dst)
	if err != nil {
		t.Fatalf("空家目录也应能导出: %v", err)
	}
	if man.Skills != 0 || man.MemorySize != 0 {
		t.Fatalf("空家目录不该有技能/记忆: %+v", man)
	}
	if _, err := a.ExportBot(99, filepath.Join(t.TempDir(), "x.adabot")); err == nil {
		t.Fatal("不存在的机器人应报错")
	}
}

// TestHomeRootFollowsStatePath 守住家目录根:默认跟随 state.json 所在目录,
// 设置里改了就跟设置走;路径为空时相关函数返回空串而不是拼出相对路径。
func TestHomeRootFollowsStatePath(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "cfg", "state.json")
	withStatePath(t, stateFile)
	a := &App{}
	if got, want := a.HomeRoot(), filepath.Join(filepath.Dir(stateFile), HomeDirName); got != want {
		t.Fatalf("默认家目录根应跟随 state.json: got %s want %s", got, want)
	}
	if got := a.BotHome(7); got != filepath.Join(a.HomeRoot(), "bots", "7") {
		t.Fatalf("机器人家目录不对: %s", got)
	}
	if got := a.OrchHome(3); got != filepath.Join(a.HomeRoot(), "bots", "3", "orchestration") {
		t.Fatalf("编排目录不对: %s", got)
	}
	a.Prefs.HomeRoot = filepath.Join(t.TempDir(), "自定义")
	if got := a.HomeRoot(); got != a.Prefs.HomeRoot {
		t.Fatalf("设置里的家目录根没有生效: %s", got)
	}
	if a.BotHome(0) != "" || a.OrchSkillDir(0) != "" {
		t.Fatal("无效 id 应返回空串,而不是拼出相对路径")
	}
}
