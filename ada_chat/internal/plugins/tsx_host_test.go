package plugins

// ada_tsx 宿主桥测试(批2):format 3 产物装载、槽位视图、
// dispatch 白名单复核、事件名空间、卸载回收。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_plugin"
	tsx "github.com/issueye/ada_tsx"

	"ada_chat/internal/app"
)

// writeTSXPlugin 造一个 format 3 插件目录:bundle 由 ada_tsx
// BuildBundle 真编译,ui.manifest.json 按 format 3 落盘。
func writeTSXPlugin(t *testing.T, capabilities []string) string {
	t.Helper()
	dir := t.TempDir()
	uiDir := filepath.Join(dir, "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bundle, err := tsx.BuildBundle(tsx.BuildOptions{
		Entry: "Card.tsx",
		Modules: map[string]string{
			"Card.tsx": `
				import { Column, Text, Button } from "mygo/ui";
				import { host, hostEvents, onEvent, useSignal } from "mygo/go";
				import { createSignal } from "mygo/ui";
				export default function Card() {
					const [msg, setMsg] = createSignal("idle");
					const [theme] = useSignal("theme");
					onEvent("plugin.tsx-demo.ping", (p) => setMsg("ping:" + p.n));
					async function load() {
						try {
							const bots = await host.dispatch("host.bots.list");
							setMsg("bots:" + (bots || []).length);
						} catch (e) { setMsg("denied:" + String(e)) }
					}
					async function loadDenied() {
						try {
							await host.dispatch("host.settings.get");
							setMsg("settings:allowed");
						} catch (e) { setMsg("settings:denied") }
					}
					return <Column>
						<Text>{msg}</Text>
						<Text>{theme() ? "theme:yes" : "theme:no"}</Text>
						<Button onClick={load}>load</Button>
						<Button onClick={loadDenied}>denied</Button>
						<Button onClick={() => hostEvents.emit("page.open", {})}>open</Button>
					</Column>;
				}`,
		},
	})
	if err != nil {
		t.Fatalf("BuildBundle: %v", err)
	}
	sum := sha256.Sum256(bundle)
	if err := os.WriteFile(filepath.Join(uiDir, ada_plugin.BundleName), bundle, 0o644); err != nil {
		t.Fatal(err)
	}
	artifact := &ada_plugin.Manifest{
		Format: ada_plugin.ArtifactFormat, Compiler: ada_plugin.CompilerID,
		Runtime: ada_plugin.RuntimeID, Entry: "Card",
		Components: []ada_plugin.ComponentEntry{{Name: "Card", Module: "Card.tsx"}},
		Files: []ada_plugin.FileEntry{{
			Name: ada_plugin.BundleName, SHA256: hex.EncodeToString(sum[:]), Bytes: len(bundle),
		}},
	}
	digest, err := artifact.ComputeDigest()
	if err != nil {
		t.Fatal(err)
	}
	artifact.Digest = digest
	raw, _ := json.MarshalIndent(artifact, "", "  ")
	if err := os.WriteFile(filepath.Join(uiDir, ada_plugin.ArtifactName), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	capsJSON, _ := json.Marshal(capabilities)
	manifest := `{
		"id": "tsx-demo", "name": "TSX demo", "version": "0.1.0", "kind": "ui",
		"caps": ["ui"],
		"ui": {"apiVersion": 2, "dir": "ui", "entry": "Card", "components": ["Card"],
			"slots": [{"slot": "sidebar.item", "component": "Card", "title": "TSX"}, {"slot": "page.main", "component": "Card", "title": "TSX 整页"}],
			"capabilities": ` + string(capsJSON) + `, "digest": "` + digest + `"}
	}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestTSXHostLoadDispatchEventsUnload(t *testing.T) {
	h, err := New(&app.App{}, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主失败: %v", err)
	}
	t.Cleanup(h.Stop)

	dir := writeTSXPlugin(t, []string{"host.bots.list"})
	id, err := h.LoadDir(dir)
	if err != nil {
		t.Fatalf("装载 format 3 插件失败: %v", err)
	}
	if id != "tsx-demo" {
		t.Fatalf("id = %q", id)
	}
	if !h.Has("sidebar.item") {
		t.Fatal("sidebar.item 槽位应有 tsx 视图")
	}
	found := false
	for _, p := range h.Plugins() {
		if p.ID == "tsx-demo" {
			found = true
			if p.Trust != "third-party" {
				t.Fatalf("手工投放 trust 应裁剪为 third-party,实际 %q", p.Trust)
			}
		}
	}
	if !found {
		t.Fatal("Plugins() 应含 tsx-demo")
	}

	// 挂载槽位视图:主题令牌已下发,dispatch 白名单内可调、
	// 白名单外被 Authorize 拒绝,事件经名空间到达。
	page := ui.NewTester(func() { h.DrawRetained("sidebar.item") }, 400, 300)
	defer page.Close()
	page.Frame()
	if !page.HasExactText("theme:yes") {
		t.Fatalf("主题令牌未下发: %v", page.Texts())
	}
	if err := page.Click("load"); err != nil {
		t.Fatalf("点击 load 失败: %v (%v)", err, page.Texts())
	}
	waitForText(t, page, "bots:0")
	if err := page.Click("denied"); err != nil {
		t.Fatalf("点击 denied 失败: %v (%v)", err, page.Texts())
	}
	waitForText(t, page, "settings:denied")
	if err := h.emitTo("tsx-demo", "ping", map[string]any{"n": 7}); err != nil {
		t.Fatal(err)
	}
	waitForText(t, page, "ping:7")

	// 插件→宿主事件:hostEvents.emit 进 onPluginEvent,身份绑定。
	if err := page.Click("open"); err != nil {
		t.Fatalf("点击 open 失败: %v (%v)", err, page.Texts())
	}
	page.Frame()
	// hostEvents.emit 到达宿主 onPluginEvent 且身份为 tsx-demo
	// (page.open 使其成为整页 owner;名空间由宿主按绑定身份加)。
	if owner := h.PageOwner(); owner != "tsx-demo" {
		t.Fatalf("page.open 事件应以 tsx-demo 身份到达,owner=%q", owner)
	}
	h.ClosePage()

	if err := h.Unload("tsx-demo"); err != nil {
		t.Fatal(err)
	}
	if h.Has("sidebar.item") && len(h.tsxSlotViews("sidebar.item")) > 0 {
		t.Fatal("卸载后槽位视图应回收")
	}
	if h.pluginLoaded("tsx-demo") {
		t.Fatal("卸载后不应仍装载")
	}
}

func waitForText(t *testing.T, page *ui.Tester, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		page.Frame()
		if page.HasExactText(want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待文本 %q 超时,当前 %v", want, page.Texts())
}

func TestTSXSecurityGrading(t *testing.T) {
	lim := ada_plugin.LimitsForTrust("third-party")
	sec := tsxSecurityFor("third-party", lim)
	if sec.Capabilities.Clipboard || sec.Capabilities.OpenURL || sec.Capabilities.Shortcut || sec.Capabilities.Theme {
		t.Fatalf("third-party 应裁剪 clipboard/openURL/shortcut/theme: %+v", sec.Capabilities)
	}
	if !sec.Capabilities.Toast || !sec.Capabilities.Announce {
		t.Fatalf("third-party 应保留 toast/announce: %+v", sec.Capabilities)
	}
	sec = tsxSecurityFor("verified", ada_plugin.LimitsForTrust("verified"))
	if !sec.Capabilities.Clipboard || sec.Capabilities.Shortcut {
		t.Fatalf("verified 居中口径不对: %+v", sec.Capabilities)
	}
	sec = tsxSecurityFor("official", ada_plugin.LimitsForTrust("official"))
	if !sec.Capabilities.Shortcut || !sec.Capabilities.Theme {
		t.Fatalf("official 应全面: %+v", sec.Capabilities)
	}
	if sec.Limits.MaxNodes != ada_plugin.LimitsForTrust("official").MaxNodes {
		t.Fatal("限额应透传到 ada_tsx Security.Limits")
	}
}

func TestCallLimiter(t *testing.T) {
	l := newCallLimiter(0.001, 2) // 几乎不补充
	if !l.allow() || !l.allow() {
		t.Fatal("burst 内应放行")
	}
	if l.allow() {
		t.Fatal("超 burst 应拒绝(host 调用频率限额)")
	}
}

func TestInvokeHostServiceConversion(t *testing.T) {
	type in struct {
		Name string `json:"name"`
		N    int    `json:"n"`
	}
	fn := func(v in) (string, error) { return v.Name + strings.Repeat("x", v.N), nil }
	got, err := invokeHostService(t.Context(), "host.demo", fn,
		[]any{map[string]any{"name": "a", "n": float64(3)}})
	if err != nil || got != "axxx" {
		t.Fatalf("invoke = %v, %v", got, err)
	}
}
