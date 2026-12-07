package app

// 机器人导出/导入的行为矩阵:round-trip、敏感信息不导出、越界条目拒绝。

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

// TestBotBundleRoundTrip 守住导出→导入:资料、记忆、技能都回来,
// 环境变量(可能含密钥)与 MCP 配置不进包,导入落在新的工作区。
func TestBotBundleRoundTrip(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "cfg", "state.json")
	withStatePath(t, stateFile)

	ws := t.TempDir()
	writeSkill(t, filepath.Join(ws, "skills", "alpha"), "---\nname: Alpha\ndescription: 第一条技能\n---")
	writeSkill(t, filepath.Join(ws, ".ada", "skills", "beta"), "---\nname: Beta\n---")
	// 不是技能目录(没有 SKILL.md)不应进包。
	plain := filepath.Join(ws, "skills", "notes")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plain, "x.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// MCP 配置可能含 token,也不进包。
	if err := os.WriteFile(filepath.Join(ws, ".ada", "mcp.json"), []byte(`{"servers":{"s":{"env":{"TOKEN":"t"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	memory := `{"version":1,"records":[{"id":"m1","text":"用户偏好深色"}]}`
	if err := os.WriteFile(filepath.Join(ws, ".ada", "memory.json"), []byte(memory), 0o600); err != nil {
		t.Fatal(err)
	}
	tasks := `[{"id":1,"title":"跑测试","status":"open"}]`
	if err := os.WriteFile(filepath.Join(ws, ".ada", "tasks.json"), []byte(tasks), 0o600); err != nil {
		t.Fatal(err)
	}

	a := &App{Engine: &queueEngine{}}
	bot, err := a.AddBot(Bot{
		Name: "甲", Workspace: ws, Instruction: "按步骤来",
		Permission: PermissionReadOnly, Model: "m1", Thinking: "high",
		Icon: "robot", Color: "#123456",
		Env: map[string]string{"ADA_SECRET_KEY": "sk-should-not-export"},
	})
	if err != nil {
		t.Fatalf("AddBot: %v", err)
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
		"manifest.json", "files/.ada/memory.json", "files/.ada/tasks.json",
		"files/skills/alpha/SKILL.md", "files/.ada/skills/beta/SKILL.md",
	} {
		if !names[want] {
			t.Fatalf("包里缺少 %s: %v", want, names)
		}
	}
	for name := range names {
		if strings.Contains(name, "notes") || strings.Contains(name, "mcp.json") {
			t.Fatalf("非技能目录或 MCP 配置不应进包: %s", name)
		}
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

	// 导入:同名机器人自动加序号,Env 不还原,工作区是新的托管目录。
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
	if imported.Workspace == ws {
		t.Fatal("导入不应复用原工作区")
	}
	root := filepath.Join(filepath.Dir(stateFile), "bots")
	if !strings.HasPrefix(imported.Workspace, root) {
		t.Fatalf("导入工作区应落在 %s 下,得到 %s", root, imported.Workspace)
	}
	gotMem, err := os.ReadFile(filepath.Join(imported.Workspace, ".ada", "memory.json"))
	if err != nil || string(gotMem) != memory {
		t.Fatalf("记忆没有还原: %v %q", err, gotMem)
	}
	for _, rel := range []string{"skills/alpha/SKILL.md", ".ada/skills/beta/SKILL.md"} {
		if _, err := os.Stat(filepath.Join(imported.Workspace, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("技能没有还原(%s): %v", rel, err)
		}
	}
	gotTasks, err := os.ReadFile(filepath.Join(imported.Workspace, ".ada", "tasks.json"))
	if err != nil || string(gotTasks) != tasks {
		t.Fatalf("任务清单没有还原: %v %q", err, gotTasks)
	}
	if _, err := os.Stat(filepath.Join(imported.Workspace, "skills", "notes")); err == nil {
		t.Fatal("非技能目录不应被导入")
	}

	// 同一个包再导一次:名字继续加序号,工作区也不会撞车。
	again, err := a.ImportBot(dst)
	if err != nil {
		t.Fatalf("第二次 ImportBot: %v", err)
	}
	if again.Name != "甲 3" {
		t.Fatalf("第二次导入应继续加序号,得到 %q", again.Name)
	}
	if again.Workspace == imported.Workspace || !strings.HasSuffix(again.Workspace, "-2") {
		t.Fatalf("第二次导入应使用新的工作区目录,得到 %s", again.Workspace)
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
		"未知格式": {"format": "other", "version": 1, "bot": map[string]any{"name": "x"}},
		"未知版本": {"format": BundleFormat, "version": 99, "bot": map[string]any{"name": "x"}},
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
	writeRawBundle(t, src, map[string]any{"format": BundleFormat, "version": BundleVersion, "bot": map[string]any{"name": "x"}}, nil)
	_ = os.Remove(src)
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

// TestBotBundleImportUsesBotRoot 守住「机器人根目录」偏好:导入的工作区建在它下面,
// 而不是配置目录旁的默认 bots/;根目录里已有同名目录时也只在这个根里换名字。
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
		"files/.ada/memory.json": `{"records":[]}`,
	})
	bot, err := a.ImportBot(src)
	if err != nil {
		t.Fatalf("ImportBot: %v", err)
	}
	if filepath.Dir(bot.Workspace) != root {
		t.Fatalf("导入工作区应落在根目录 %s 下,得到 %s", root, bot.Workspace)
	}
	if _, err := os.Stat(filepath.Join(bot.Workspace, ".ada", "memory.json")); err != nil {
		t.Fatalf("记忆应写进新工作区: %v", err)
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
// 宿主进程的 cwd 解析,导入后工作区落在哪里不可预期。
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

// TestBotBundleExportRequiresWorkspace 守住空工作目录的报错。
func TestBotBundleExportRequiresWorkspace(t *testing.T) {
	a := &App{Engine: &queueEngine{}}
	a.Bots = []*Bot{{ID: 1, Name: "无目录"}}
	if _, err := a.ExportBot(1, filepath.Join(t.TempDir(), "x.adabot")); err == nil {
		t.Fatal("没有工作目录时应报错")
	}
	if _, err := a.ExportBot(99, filepath.Join(t.TempDir(), "x.adabot")); err == nil {
		t.Fatal("不存在的机器人应报错")
	}
}

// TestBotBundleImportToChosenFolder 导入到用户选的文件夹:直接用它当工作区,
// 已有无关文件保留;导入前后都能列出会被覆盖的同名文件。
func TestBotBundleImportToChosenFolder(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	ws := t.TempDir()
	writeSkill(t, filepath.Join(ws, "skills", "alpha"), "---\nname: Alpha\n---")
	if err := os.MkdirAll(filepath.Join(ws, ".ada"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".ada", "memory.json"), []byte(`{"records":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &App{Engine: &queueEngine{}}
	bot, err := a.AddBot(Bot{Name: "甲", Workspace: ws})
	if err != nil {
		t.Fatalf("AddBot: %v", err)
	}
	dst := filepath.Join(t.TempDir(), "甲.adabot")
	if _, err := a.ExportBot(bot.ID, dst); err != nil {
		t.Fatalf("ExportBot: %v", err)
	}

	target := t.TempDir()
	keep := filepath.Join(target, "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if conflicts, err := CheckBotBundleConflicts(dst, target); err != nil || len(conflicts) != 0 {
		t.Fatalf("空文件夹不应有冲突: %v %v", conflicts, err)
	}
	imported, err := a.ImportBotTo(dst, target)
	if err != nil {
		t.Fatalf("ImportBotTo: %v", err)
	}
	if imported.Workspace != target {
		t.Fatalf("应直接使用所选文件夹: %s", imported.Workspace)
	}
	if body, err := os.ReadFile(keep); err != nil || string(body) != "keep" {
		t.Fatalf("无关文件不应被删: %q %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(target, ".ada", "memory.json")); err != nil {
		t.Fatalf("记忆应写入所选文件夹: %v", err)
	}
	if conflicts, err := CheckBotBundleConflicts(dst, target); err != nil || len(conflicts) < 2 {
		t.Fatalf("导入后应列出同名文件: %v %v", conflicts, err)
	}
	if _, err := a.ImportBotTo(dst, filepath.Join(target, "missing")); err == nil {
		t.Fatal("目标文件夹不存在时应报错")
	}
}
