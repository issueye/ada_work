package validationguide

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	fslocal "github.com/issueye/ada_go_v2/plugins/provider/fs-local"
	seamfs "github.com/issueye/ada_go_v2/plugins/seam/fs"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

type fakeSession struct {
	id   string
	meta session.Meta
}

func (f *fakeSession) ID() string         { return f.id }
func (f *fakeSession) Meta() session.Meta { return f.meta }
func (f *fakeSession) Append(...session.Event) ([]uint64, error) {
	return []uint64{1}, nil
}
func (f *fakeSession) Events(uint64, int) ([]session.Event, error) { return nil, nil }
func (f *fakeSession) Subscribe(uint64) (<-chan session.Event, contract.Dispose) {
	return nil, func(context.Context) error { return nil }
}
func (f *fakeSession) Turn() session.TurnInfo { return session.TurnInfo{ID: "turn-1"} }
func (f *fakeSession) Fork(uint64) (session.Session, contract.Dispose, error) {
	return f, nil, nil
}
func (f *fakeSession) Compact(context.Context, uint64, session.Event) error { return nil }
func (f *fakeSession) Project(string) (any, error)                          { return nil, nil }

// mountGuide 装 seam/fs + fs-local(工作区=dir)+ 本插件,
// 返回请求组装函数:带 Brief 会话跑 llm/request waterfall。
func mountGuide(t *testing.T, dir string) func(meta session.Meta, turnID string) []llm.Message {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	kernaltest.MountReady(t, context.Background(), app, seamfs.Plugin(), nil)
	kernaltest.MountReady(t, context.Background(), app, fslocal.Plugin(), map[string]any{"workspace": dir})
	kernaltest.MountReady(t, context.Background(), app, Plugin(), nil)
	return func(meta session.Meta, turnID string) []llm.Message {
		t.Helper()
		sess := &fakeSession{id: "s1", meta: meta}
		ctx := session.WithSession(context.Background(), sess)
		req := &llm.Request{
			SessionID: "s1", TurnID: turnID,
			Messages: []llm.Message{{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "干活"}}}},
		}
		out, err := app.Root().Waterfall(ctx, llm.EventRequest, req)
		if err != nil {
			t.Fatalf("waterfall 失败: %v", err)
		}
		return out.(*llm.Request).Messages
	}
}

func briefMeta() session.Meta {
	return session.Meta{ExecMode: "robot", Kind: "main", Brief: &session.BriefInfo{Goal: "改代码"}}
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

func lastText(msgs []llm.Message) string {
	if len(msgs) == 0 {
		return ""
	}
	return msgs[len(msgs)-1].Text()
}

// TestGuideInjectsDiscoveredCommands:根标记发现、固定脚本名
// 白名单(仓库脚本内容不注入命令)、Makefile test 目标、
// 尾注入位置与文案与原宿主 preamble 等价。
func TestGuideInjectsDiscoveredCommands(t *testing.T) {
	dir := t.TempDir()
	if msgs := mountGuide(t, dir)(briefMeta(), "turn-1"); !strings.Contains(lastText(msgs), "无验证记录") {
		t.Fatalf("空目录应明示无验证记录: %v", msgs)
	}
	writeFile(t, filepath.Join(dir, "go.mod"), "module x\n")
	writeFile(t, filepath.Join(dir, "package.json"),
		`{"scripts":{"test":"vitest","deploy":"rm -rf /","lint":"eslint ."}}`)
	writeFile(t, filepath.Join(dir, "Makefile"), "build:\n\techo hi\ntest:\n\tgo test ./...\n")
	msgs := mountGuide(t, dir)(briefMeta(), "turn-1")
	text := lastText(msgs)
	if len(msgs) != 2 || msgs[1].Role != llm.RoleUser {
		t.Fatalf("验证段应尾注入一条 user 消息: %+v", msgs)
	}
	for _, want := range []string{"【验证闭环】", "go vet ./...", "go test ./...", "npm run lint", "npm run test", "make test", "observation"} {
		if !strings.Contains(text, want) {
			t.Fatalf("验证段缺 %q: %s", want, text)
		}
	}
	if strings.Contains(text, "rm -rf") || strings.Contains(text, "deploy") {
		t.Fatalf("仓库脚本内容不得注入命令: %s", text)
	}
}

// TestGuideMultiModule:根+一层子目录带 cd,隐藏/node_modules/
// 二层不扫,隐藏模块漏发现明示。
func TestGuideMultiModule(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "ada_chat", "go.mod"), "module chat\n")
	writeFile(t, filepath.Join(dir, "ada_go", "go.mod"), "module go\n")
	writeFile(t, filepath.Join(dir, "web", "package.json"), `{"scripts":{"check":"tsc","test":"vitest"}}`)
	writeFile(t, filepath.Join(dir, ".hidden", "go.mod"), "module hidden\n")
	writeFile(t, filepath.Join(dir, "node_modules", "pkg", "package.json"), `{"scripts":{"test":"x"}}`)
	writeFile(t, filepath.Join(dir, "ada_chat", "nested", "go.mod"), "module nested\n")

	text := lastText(mountGuide(t, dir)(briefMeta(), "turn-1"))
	for _, want := range []string{
		`cd "ada_chat" && go test ./...`, `cd "ada_go" && go vet ./...`,
		`cd "web" && npm run test`, "各模块结局分别汇报", "隐藏子目录带项目标记",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("多模块验证段缺 %q: %s", want, text)
		}
	}
	for _, bad := range []string{"hidden\" &&", "node_modules", "nested", "npm run check"} {
		if strings.Contains(text, bad) {
			t.Fatalf("不应扫隐藏/node_modules/二层/非白名单脚本 %q: %s", bad, text)
		}
	}
}

// TestGuideOnlyBriefSessions:无契约(AGENT/子代理)不注入,
// 与原宿主 preamble 段同门,不扩大口径。
func TestGuideOnlyBriefSessions(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go.mod"), "module x\n")
	run := mountGuide(t, dir)
	if msgs := run(session.Meta{ExecMode: "agent"}, "turn-1"); len(msgs) != 1 {
		t.Fatalf("AGENT 无契约不应注入: %+v", msgs)
	}
	if msgs := run(briefMeta(), "turn-1"); len(msgs) != 2 {
		t.Fatalf("机器人带契约应注入: %+v", msgs)
	}
	// 同轮缓存:标记文件轮内新增不改本轮尾段(轮内稳定),
	// 下一轮重扫。
	writeFile(t, filepath.Join(dir, "Cargo.toml"), "[package]\n")
	if text := lastText(run(briefMeta(), "turn-1")); strings.Contains(text, "cargo test") {
		t.Fatalf("同轮应走缓存不重扫: %s", text)
	}
	if text := lastText(run(briefMeta(), "turn-2")); !strings.Contains(text, "cargo test") {
		t.Fatalf("下一轮应重扫发现 cargo: %s", text)
	}
}

// TestGuideSymlinkDefenses:指向工作区外的符号链接子目录
// 不纳入并明示;指向区内的照扫;断链静默跳过。
func TestGuideSymlinkDefenses(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 符号链接需特权,真机验收")
	}
	dir := t.TempDir()
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "go.mod"), "module outside\n")
	writeFile(t, filepath.Join(dir, "real", "go.mod"), "module real\n")
	if err := os.Symlink(outside, filepath.Join(dir, "ext")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "real"), filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "不存在"), filepath.Join(dir, "broken")); err != nil {
		t.Fatal(err)
	}
	text := lastText(mountGuide(t, dir)(briefMeta(), "turn-1"))
	if strings.Contains(text, `cd "ext"`) {
		t.Fatalf("外部链接不应纳入发现: %s", text)
	}
	if !strings.Contains(text, "ext 是指向工作区外的符号链接") {
		t.Fatalf("外部链接应明示: %s", text)
	}
	if !strings.Contains(text, `cd "alias" && go test ./...`) {
		t.Fatalf("区内链接应照扫: %s", text)
	}
	if strings.Contains(text, "broken") {
		t.Fatalf("断链应静默跳过: %s", text)
	}
}

// TestGuideUnsafeDirNameAndMarkerDefenses:危险目录名不发
// 命令并明示;标记是 FIFO/目录/坏 JSON/过大时明示未发现,
// 不阻塞、不静默。
func TestGuideUnsafeDirNameAndMarkerDefenses(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "bad$name", "go.mod"), "module bad\n")
	writeFile(t, filepath.Join(dir, "good", "go.mod"), "module good\n")
	text := lastText(mountGuide(t, dir)(briefMeta(), "turn-1"))
	if strings.Contains(text, "bad$name") {
		t.Fatalf("危险目录名不应进命令: %s", text)
	}
	if !strings.Contains(text, "含不安全字符未发现验证命令") ||
		!strings.Contains(text, `cd "good" && go test ./...`) {
		t.Fatalf("危险名明示/正常模块发现不对: %s", text)
	}

	dir2 := t.TempDir()
	writeFile(t, filepath.Join(dir2, "package.json"), "{bad json")
	if err := os.MkdirAll(filepath.Join(dir2, "Makefile"), 0o755); err != nil {
		t.Fatal(err)
	}
	text = lastText(mountGuide(t, dir2)(briefMeta(), "turn-1"))
	if !strings.Contains(text, "package.json 存在但过大/不可读/解析失败") ||
		!strings.Contains(text, "Makefile 存在但不是可读的普通文件") {
		t.Fatalf("坏标记应明示: %s", text)
	}

	if runtime.GOOS != "windows" {
		dir3 := t.TempDir()
		if err := syscall.Mkfifo(filepath.Join(dir3, "go.mod"), 0o644); err != nil {
			t.Skipf("Mkfifo 不可用: %v", err)
		}
		// FIFO 标记:发现不能阻塞在 open 上,明示不是普通文件。
		text = lastText(mountGuide(t, dir3)(briefMeta(), "turn-1"))
		if !strings.Contains(text, "go.mod 存在但不是可读的普通文件") {
			t.Fatalf("FIFO 标记应明示: %s", text)
		}
	}
}

// TestGuideTruncationAndMarkerGuards:超扫描上限明示漏发现
// 数;超限 package.json/Makefile 不解析并明示。
func TestGuideTruncationAndMarkerGuards(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 70; i++ {
		name := "modx" + string(rune('0'+i/10)) + string(rune('0'+i%10))
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if i == 69 {
			writeFile(t, filepath.Join(dir, name, "go.mod"), "module late\n")
		}
	}
	text := lastText(mountGuide(t, dir)(briefMeta(), "turn-1"))
	if !strings.Contains(text, "超出扫描上限") || !strings.Contains(text, "6 个子目录") {
		t.Fatalf("超上限应明示漏发现数: %s", text)
	}

	dir2 := t.TempDir()
	writeFile(t, filepath.Join(dir2, "package.json"),
		`{"scripts":{"test":"x"},"pad":"`+strings.Repeat("a", 1<<20)+`"}`)
	writeFile(t, filepath.Join(dir2, "Makefile"),
		"test:\n\techo hi\n#"+strings.Repeat("a", 256<<10))
	text = lastText(mountGuide(t, dir2)(briefMeta(), "turn-1"))
	if strings.Contains(text, "npm run test") || strings.Contains(text, "make test") {
		t.Fatalf("超限标记不应解析出命令: %s", text)
	}
	if !strings.Contains(text, "package.json 存在但过大") || !strings.Contains(text, "Makefile 存在但过大") {
		t.Fatalf("超限标记应明示: %s", text)
	}
}

// TestGuideDirNameInjection:空格/& 目录名双引号引用是字面量;
// 换行/展开字符名不发现命令,说明不被注入行;负号目录带
// ./ 前缀不切 HOME。
func TestGuideDirNameInjection(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"my mod & evil", "bad\nname", "$(evil)", "100%PATH%", "-P"} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			continue
		}
		writeFile(t, filepath.Join(p, "go.mod"), "module x\n")
	}
	text := lastText(mountGuide(t, dir)(briefMeta(), "turn-1"))
	if !strings.Contains(text, `cd "my mod & evil" && go test ./...`) {
		t.Fatalf("含空格/& 目录名应双引号引用: %s", text)
	}
	if !strings.Contains(text, `cd "./-P" && go test ./...`) || strings.Contains(text, `cd "-P"`) {
		t.Fatalf("负号目录应带 ./ 前缀: %s", text)
	}
	for _, bad := range []string{"bad\nname", "$(evil)", "%PATH%"} {
		if strings.Contains(text, bad) {
			t.Fatalf("危险目录名不应进说明: %q in %s", bad, text)
		}
	}
}

// TestGuideRootUnreadableNote:fs 底座未就绪/根不可读明示
// 未发现,不静默当无命令。
func TestGuideRootUnreadableNote(t *testing.T) {
	g := newGuide(seamfs.NewChain())
	disc := g.discover(context.Background())
	if len(disc.Commands) != 0 || len(disc.Notes) != 1 ||
		!strings.Contains(disc.Notes[0], "根目录不可读") {
		t.Fatalf("根不可读应明示: %+v", disc)
	}
}
