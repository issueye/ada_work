package bridge_test

// plugin_activate 集成(批 G1+G2):scaffold 生成 → 动态装配 →
// 工具可调用 → bus 发激活通知;fullstack 权限面先 pending_consent,
// 桌面同意(写 consent 记录)后再次激活完成装配并经 bus 发结果。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/assemble"
	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	seamhost "github.com/issueye/ada_go_v2/plugins/seam/host"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// fakeActivateHost 模拟 rpc 宿主:plugin.activate 在本进程执行
// (与 host/rpc 的 activateClient 同语义),bus.publish 记录主题。
type fakeActivateHost struct {
	activator *assemble.Activator
	topics    []string
	texts     map[string]string
}

func (f *fakeActivateHost) Capabilities() seamhost.Capabilities {
	return seamhost.Capabilities{Extensions: []string{"bus"}}
}
func (f *fakeActivateHost) ReadTextFile(context.Context, string, string, int, int) (string, error) {
	return "", nil
}
func (f *fakeActivateHost) WriteTextFile(context.Context, string, string, string) error { return nil }
func (f *fakeActivateHost) Invoke(ctx context.Context, sessionID, method string, params map[string]any, out any) error {
	switch method {
	case "bus.publish":
		topic, _ := params["topic"].(string)
		f.topics = append(f.topics, topic)
		if f.texts == nil {
			f.texts = map[string]string{}
		}
		f.texts[topic], _ = params["text"].(string)
		return marshalInto(map[string]any{"id": "m1", "topic": topic, "matched": 1}, out)
	case "plugin.activate":
		dir, _ := params["dir"].(string)
		id, _ := params["id"].(string)
		res, err := f.activator.Activate(ctx, assemble.ActivateRequest{
			Dir: dir, ID: id, SessionID: sessionID,
			Notify: func(_ context.Context, topic, text string, _ map[string]string) error {
				f.topics = append(f.topics, topic)
				if f.texts == nil {
					f.texts = map[string]string{}
				}
				f.texts[topic] = text
				return nil
			},
		})
		if err != nil {
			return err
		}
		return marshalInto(res, out)
	default:
		return marshalInto(map[string]any{}, out)
	}
}

func marshalInto(v any, out any) error {
	if out == nil {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// mountActivateStack 装配 seam-tools/fs/host + plugin-helper +
// Activator(private 落点 = <ws>/plugins,与 scaffoldTestDirs 一致)。
func mountActivateStack(t *testing.T, ws string, consent assemble.ConsentChecker) (*tools.Registry, *fakeActivateHost) {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountBuiltinReadyOK(t, app, "seam-tools", nil)
	mountBuiltinReadyOK(t, app, "seam-fs", nil)
	mountBuiltinReadyOK(t, app, "seam-host", nil)
	dirs := scaffoldTestDirs(ws)
	roots := make([]string, 0, len(dirs))
	for _, d := range dirs {
		if dir, ok := d.(string); ok {
			roots = append(roots, dir)
		}
	}
	mountBuiltinReadyOK(t, app, "fs-local", map[string]any{
		"workspace": ws, "readRoots": roots, "writeRoots": roots,
	})
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	act, err := assemble.NewActivator(app, lookup, assemble.ActivatorOptions{
		Dirs: []plugin.ScopedDir{
			{Scope: plugin.ScopeGlobal, Dir: dirs["global"].(string)},
			{Scope: plugin.ScopeShared, Dir: dirs["shared"].(string)},
			{Scope: plugin.ScopeWorkspace, Dir: dirs["workspace"].(string)},
			{Scope: plugin.ScopePrivate, Dir: dirs["private"].(string)},
		},
		Consent: consent,
	})
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeActivateHost{activator: act}
	reg := kernaltest.Service[*seamhost.Registry](t, app, seamhost.ServiceName)
	if _, err := reg.Set(fake); err != nil {
		t.Fatal(err)
	}
	manifest, err := plugin.Load("../../plugins/tool/plugin-helper")
	if err != nil {
		t.Fatal(err)
	}
	p, err := lookup(manifest)
	if err != nil {
		t.Fatal(err)
	}
	mountReadyOK(t, app, p, map[string]any{"scaffoldDirs": dirs})
	return kernaltest.Service[*tools.Registry](t, app, "tools"), fake
}

// TestPluginActivateToolShape 纯工具骨架无权限面:scaffold →
// activate → 工具立刻可调用(下一轮可见的下限),bus 发激活通知。
func TestPluginActivateToolShape(t *testing.T) {
	ws := t.TempDir()
	reg, fake := mountActivateStack(t, ws, nil)
	res := pluginCall(t, reg, "plugin_scaffold", map[string]any{
		"id": "echo-helper", "shape": "tool", "summary": "回显", "tool": "echo_run",
	})
	if res.Status != tools.StatusOK {
		t.Fatalf("生成失败: %s", resultText(res))
	}
	dir := filepath.Join(ws, "plugins", "echo-helper")
	res = callBot(t, reg, "plugin_activate", "s1", map[string]any{"dir": dir})
	if res.Status != tools.StatusOK || !strings.Contains(resultText(res), "已激活") ||
		!strings.Contains(resultText(res), "下一轮对话可见") {
		t.Fatalf("激活结果不对: %s", resultText(res))
	}
	if len(fake.topics) != 1 || fake.topics[0] != assemble.TopicPluginActivated {
		t.Fatalf("应发激活通知: %v", fake.topics)
	}
	// 工具已注册可调用(模型侧下一轮经 tool_find/tool_exec 访问)。
	res = pluginCall(t, reg, "echo_run", map[string]any{"text": "hi"})
	if res.Status != tools.StatusOK || !strings.Contains(resultText(res), "hi") {
		t.Fatalf("新工具应可调用: %s", resultText(res))
	}
	// 改代码后再次激活热重载,不重启。
	src := filepath.Join(dir, "plugin.ts")
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte(strings.Replace(string(raw), "echo-helper: ", "echo-helper-v2: ", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	res = callBot(t, reg, "plugin_activate", "s1", map[string]any{"id": "echo-helper"})
	if res.Status != tools.StatusOK || !strings.Contains(resultText(res), "热重载") {
		t.Fatalf("改版应热重载: %s", resultText(res))
	}
	res = pluginCall(t, reg, "echo_run", map[string]any{"text": "hi"})
	if !strings.Contains(resultText(res), "echo-helper-v2") {
		t.Fatalf("热重载后应是新版行为: %s", resultText(res))
	}
}

// desktopDecideConsent 模拟桌面行内同意/拒绝:按契约改记录文件。
func desktopDecideConsent(t *testing.T, path, id, status string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Version int              `json:"version"`
		Records []map[string]any `json:"records"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	for _, r := range f.Records {
		if r["pluginId"] == id {
			r["status"] = status
			r["decidedAt"] = "2026-12-25T17:00:00+08:00"
			r["decidedBy"] = "desktop"
			if status == assemble.ConsentStatusApproved {
				r["approvedSurface"] = r["surface"]
				delete(r, "expansion")
			}
		}
	}
	out, err := json.MarshalIndent(map[string]any{"version": f.Version, "records": f.Records}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestPluginActivateFullstackConsent 全栈骨架带权限面:先
// pending_consent 不装配 → 桌面同意 → 再次激活装配 → 工具
// 调用经 bus 发结果,激活通知也在 bus 上。
func TestPluginActivateFullstackConsent(t *testing.T) {
	ws := t.TempDir()
	consentPath := filepath.Join(ws, "data", "plugin-consent.json")
	reg, fake := mountActivateStack(t, ws, assemble.NewConsentStore(consentPath))
	res := pluginCall(t, reg, "plugin_scaffold", map[string]any{
		"id": "fullstack-check", "shape": "fullstack", "name": "检查面板示例",
		"summary": "检查类工具产出结果列表,经 bus 发到右侧面板", "tool": "fullstack_check",
	})
	if res.Status != tools.StatusOK {
		t.Fatalf("生成失败: %s", resultText(res))
	}
	dir := filepath.Join(ws, "plugins", "fullstack-check")
	res = callBot(t, reg, "plugin_activate", "s1", map[string]any{"dir": dir})
	text := resultText(res)
	if res.Status != tools.StatusOK || !strings.Contains(text, "pending") && !strings.Contains(text, "待同意") {
		t.Fatalf("应 pending_consent: %s", text)
	}
	if !strings.Contains(text, "bus.publish") {
		t.Fatalf("应列待同意权限面明细: %s", text)
	}
	// 未同意:工具不可调用。
	if _, err := reg.Invoke(context.Background(), tools.CallInfo{Name: "fullstack_check", Args: []byte("{}")}); err == nil {
		t.Fatal("未同意不得装配:工具不应存在")
	}
	if len(fake.topics) != 1 || fake.topics[0] != assemble.TopicPluginConsentPending {
		t.Fatalf("应发待同意通知: %v", fake.topics)
	}

	desktopDecideConsent(t, consentPath, "fullstack-check", assemble.ConsentStatusApproved)
	res = callBot(t, reg, "plugin_activate", "s1", map[string]any{"dir": dir})
	if res.Status != tools.StatusOK || !strings.Contains(resultText(res), "已激活") {
		t.Fatalf("同意后应装配: %s", resultText(res))
	}
	res = callBot(t, reg, "fullstack_check", "s1", map[string]any{})
	if res.Status != tools.StatusOK {
		t.Fatalf("工具应可调用: %s", resultText(res))
	}
	joined := strings.Join(fake.topics, ",")
	if !strings.Contains(joined, assemble.TopicPluginActivated) ||
		!strings.Contains(joined, "topic/fullstack-check/result") {
		t.Fatalf("bus 应有激活通知与工具结果: %v", fake.topics)
	}
}

// TestPluginActivateFullstackRejected 桌面拒绝:不装配,工具
// 不可调用,再次请求明示已拒绝。
func TestPluginActivateFullstackRejected(t *testing.T) {
	ws := t.TempDir()
	consentPath := filepath.Join(ws, "data", "plugin-consent.json")
	reg, _ := mountActivateStack(t, ws, assemble.NewConsentStore(consentPath))
	res := pluginCall(t, reg, "plugin_scaffold", map[string]any{
		"id": "fullstack-check", "shape": "fullstack", "name": "检查面板示例",
		"summary": "检查类工具产出结果列表,经 bus 发到右侧面板", "tool": "fullstack_check",
	})
	if res.Status != tools.StatusOK {
		t.Fatalf("生成失败: %s", resultText(res))
	}
	dir := filepath.Join(ws, "plugins", "fullstack-check")
	_ = callBot(t, reg, "plugin_activate", "s1", map[string]any{"dir": dir})
	desktopDecideConsent(t, consentPath, "fullstack-check", assemble.ConsentStatusRejected)
	res = callBot(t, reg, "plugin_activate", "s1", map[string]any{"dir": dir})
	if !strings.Contains(resultText(res), "已被用户拒绝") {
		t.Fatalf("应明示已拒绝: %s", resultText(res))
	}
	if _, err := reg.Invoke(context.Background(), tools.CallInfo{Name: "fullstack_check", Args: []byte("{}")}); err == nil {
		t.Fatal("拒绝不得装配:工具不应存在")
	}
}
