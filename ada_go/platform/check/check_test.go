package check_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/check"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

func manifest(id, kind string, provide, required, host []string) *plugin.Manifest {
	return &plugin.Manifest{
		ID: id, Version: "0.1.0", Kind: kind, Provide: provide,
		Inject: plugin.Inject{Required: required}, Host: host,
	}
}

func fakePool() []*plugin.Manifest {
	return []*plugin.Manifest{
		manifest("host-modules", "go", []string{"host.modules"}, nil, nil),
		manifest("seam-tools", "go", []string{"tools"}, nil, nil),
		manifest("seam-fs", "go", []string{"fs"}, nil, nil),
		manifest("fs-local", "go", nil, []string{"fs"}, nil),
		manifest("seam-host", "go", []string{"host"}, nil, nil),
		manifest("agent-loop", "go", []string{"agent", "agent.runner"}, []string{"session", "prompts", "llm", "tools"}, nil),
		manifest("seam-session", "go", []string{"session"}, nil, nil),
		manifest("session-memory", "go", nil, []string{"session"}, nil),
		manifest("seam-prompts", "go", []string{"prompts"}, nil, nil),
		manifest("seam-llm", "go", []string{"llm"}, nil, nil),
		manifest("llm-replay", "go", nil, []string{"llm"}, nil),
		manifest("system-prompt", "ts", nil, []string{"prompts"}, []string{"prompt"}),
	}
}

// 单目录推导:必需服务、host 后端与 TS 机制依赖自动拼齐,不用手写 preset。
func TestDeriveMinimalPreset(t *testing.T) {
	target := manifest("my-tool", "ts", nil, []string{"tools", "fs"}, []string{"fs"})
	target.Entry = "plugin.ts"
	d := check.Derive(target, fakePool(), check.Options{})
	if len(d.Problems) > 0 {
		t.Fatalf("推导不应有问题:%v", d.Problems)
	}
	want := []string{"host-modules", "seam-fs", "fs-local", "seam-tools", "my-tool"}
	if strings.Join(d.Enable, ",") != strings.Join(want, ",") {
		t.Fatalf("最小 preset = %v, want %v", d.Enable, want)
	}
	if !d.Plan.OK() {
		t.Fatalf("计划应可执行:%v", d.Plan.Problems)
	}
	if d.Reasons["seam-tools"] == "" || d.Reasons["fs-local"] == "" {
		t.Fatalf("每个纳入插件应有理由:%v", d.Reasons)
	}
}

// 缺服务时点名提供者;未知服务给出补法而不是只说 missing。
func TestDeriveMissingService(t *testing.T) {
	target := manifest("my-tool", "ts", nil, []string{"tools", "compaction", "billing"}, nil)
	d := check.Derive(target, fakePool(), check.Options{})
	joined := strings.Join(d.Problems, "\n")
	if !strings.Contains(joined, "compaction-basic") {
		t.Fatalf("缺 compaction 应点名 compaction-basic:%s", joined)
	}
	if !strings.Contains(joined, "billing") || !strings.Contains(joined, "inject.required") {
		t.Fatalf("未知服务应给出补法:%s", joined)
	}
}

// 冒烟栈:agent-loop/llm-replay/session-memory/system-prompt 入集,
// 回放脚本与隔离工作区配置写进克隆清单,不污染目标与候选池。
func TestDeriveSmokeStack(t *testing.T) {
	pool := fakePool()
	target := manifest("my-tool", "ts", nil, []string{"tools", "fs"}, []string{"fs"})
	d := check.Derive(target, pool, check.Options{
		Smoke: true, SmokeTool: "write_file",
		SmokeArgs: json.RawMessage(`{"path":"a.txt"}`), Workspace: "/tmp/ws",
	})
	if len(d.Problems) > 0 || !d.Plan.OK() {
		t.Fatalf("冒烟推导应通过:problems=%v plan=%v", d.Problems, d.Plan.Problems)
	}
	byID := map[string]*plugin.Manifest{}
	for _, m := range d.Manifests {
		byID[m.ID] = m
	}
	for _, id := range []string{"agent-loop", "llm-replay", "session-memory", "system-prompt"} {
		if byID[id] == nil {
			t.Fatalf("冒烟栈缺 %s:%v", id, d.Enable)
		}
	}
	steps, _ := byID["llm-replay"].Config["steps"].([]any)
	if len(steps) != 2 {
		t.Fatalf("回放脚本应为两步:%v", byID["llm-replay"].Config)
	}
	if byID["fs-local"].Config["workspace"] != "/tmp/ws" {
		t.Fatalf("fs-local 应指向隔离工作区:%v", byID["fs-local"].Config)
	}
	for _, m := range pool {
		if m.ID == "fs-local" && len(m.Config) > 0 {
			t.Fatalf("推导污染了候选池清单:%v", m.Config)
		}
	}
}

// 权限未声明:host/hostMethods/ui.capabilities/caps 各给出补哪一段。
func TestDiagnoseUndeclaredPermissions(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, content string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("plugin.ts", "import { read } from \"ada:fs\"\nimport { invoke } from \"ada:host\"\nexport function apply(ctx:any){ return invoke(\"memory.search\", {}) }\n")
	write("ui/Card.tsx", "import { host } from \"mygo/go\"\nexport default function Card(){ host.dispatch(\"host.todo.get\"); return null }\n")
	m, err := plugin.Parse([]byte(`{
		"id":"demo","version":"0.1.0","kind":"ts","entry":"plugin.ts",
		"inject":{"required":["tools"]},"host":[],"caps":["fs.write"],
		"ui":{"apiVersion":2,"dir":"ui","entry":"Card","components":["Card"],
		"slots":[{"slot":"page.main","component":"Card"}],"capabilities":[]}
	}`), dir)
	if err != nil {
		t.Fatal(err)
	}
	problems, _ := check.Diagnose(m)
	joined := strings.Join(problems, "\n")
	for _, want := range []string{
		`"host": ["fs"`, `"host": ["host"`, `"hostMethods": ["memory.search"]`,
		`"capabilities": ["host.todo.get"]`, "fs.write",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("诊断应含 %q:\n%s", want, joined)
		}
	}
}

// 未知字段报错列出合法字段,且不列 legacy 字段误导作者。
func TestExplainUnknownField(t *testing.T) {
	_, err := plugin.Parse([]byte(`{"id":"demo","version":"0.1.0","kind":"ts","entry":"plugin.ts","hosts":[]}`), "")
	if err == nil {
		t.Fatal("未知字段应报错")
	}
	msg := check.Explain(err)
	if !strings.Contains(msg, "合法字段") || !strings.Contains(msg, "hostMethods") {
		t.Fatalf("应列出合法字段:%s", msg)
	}
	if strings.Contains(msg, "/deps/") {
		t.Fatalf("不应把 legacy 字段列为合法:%s", msg)
	}
}

// 源码形态 ui:无 ui.manifest.json 时校验后端编译与入口组件,不误报缺产物。
func TestCompileSourceUI(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "ui"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"plugin.json": `{"id":"demo","version":"0.1.0","kind":"ts","entry":"plugin.ts","inject":{"required":["tools"]},"host":[],"ui":{"apiVersion":2,"dir":"ui","entry":"Card","components":["Card"],"slots":[{"slot":"page.main","component":"Card"}]}}`,
		"plugin.ts":   "export function apply(ctx:any){}\n",
		"ui/Card.tsx": "export default { name:'Card' }\n",
	}
	for rel, content := range files {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m, err := plugin.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	notes, err := check.Compile(m)
	if err != nil {
		t.Fatalf("源码形态 ui 应通过编译校验:%v", err)
	}
	if len(notes) == 0 || !strings.Contains(notes[0], "源码形态") {
		t.Fatalf("应明示源码形态口径:%v", notes)
	}
}

// 候选池发现:仓库分类布局 plugins/core/host-modules 能被找到,
// 磁盘 TS 清单补入池中。
func TestPoolDiscovery(t *testing.T) {
	root := t.TempDir()
	hm := filepath.Join(root, "plugins", "core", "host-modules")
	ts := filepath.Join(root, "plugins", "core", "compaction-basic")
	for _, d := range []string{hm, ts} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(hm, "plugin.json"),
		[]byte(`{"id":"host-modules","version":"0.1.0","kind":"go","provide":["host.modules"],"mechanismFor":["ts"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ts, "plugin.json"),
		[]byte(`{"id":"compaction-basic","version":"0.1.0","kind":"ts","entry":"plugin.ts","provide":["compaction"],"host":["llm"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ts, "plugin.ts"), []byte("export function apply(ctx:any){}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pool, note := check.Pool(filepath.Join(root, "plugins", "tool", "my-tool"))
	found := false
	for _, m := range pool {
		if m.ID == "compaction-basic" {
			found = true
		}
	}
	if !found {
		t.Fatalf("磁盘 TS 插件应入池:%s", note)
	}
}

// UI 作者面:旧 ada_t 语法/裸 import/组件缺失/default export 缺失
// 与 dispatch 未声明能力都在 Diagnose 报错(ada pack 共用口径)。
func TestDiagnoseUIAuthorSurface(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, content string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("ui/Card.tsx", "import { reactive } from 'ada:surface'\nimport x from 'lodash'\nexport const template = (<Column a-if=\"x\" />)\n")
	m, err := plugin.Parse([]byte(`{
		"id":"demo","version":"0.1.0","kind":"ui","inject":{"required":[]},
		"ui":{"apiVersion":2,"dir":"ui","entry":"Card","components":["Card","Missing"],
		"slots":[{"slot":"page.main","component":"Card"}],"capabilities":[]}
	}`), dir)
	if err != nil {
		t.Fatal(err)
	}
	problems, _ := check.Diagnose(m)
	joined := strings.Join(problems, "\n")
	for _, want := range []string{"旧 ada_t", "ada:surface", "lodash", "Missing", "default export"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("诊断应含 %q:\n%s", want, joined)
		}
	}
}

// tailwind 类名字面量在 check 期校验:写错类名打包前就红,
// 合法语义类不误报。
func TestDiagnoseClassLiterals(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, content string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("ui/Card.tsx", "import { Column, Text, cx } from \"mygo/ui\"\nexport default function Card() {\n  return <Column class=\"gap-2 p-3 rounded-md bg-panel hover:bg-fill-hover not-a-class\"><Text class=\"text-[13px] text-muted\">x</Text><Text style={cx(\"bg-nope\")}>y</Text></Column>\n}\n")
	m, err := plugin.Parse([]byte(`{
		"id":"demo","version":"0.1.0","kind":"ui","inject":{"required":[]},
		"ui":{"apiVersion":2,"dir":"ui","entry":"Card","components":["Card"],
		"slots":[{"slot":"page.main","component":"Card"}],"capabilities":[]}
	}`), dir)
	if err != nil {
		t.Fatal(err)
	}
	problems, _ := check.Diagnose(m)
	joined := strings.Join(problems, "\n")
	for _, want := range []string{"not-a-class", "bg-nope"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("诊断应含 %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "bg-panel") && strings.Contains(joined, "不合法") && !strings.Contains(joined, "not-a-class") {
		t.Fatalf("合法语义类误报:\n%s", joined)
	}
}

// 槽位门禁:未知槽位/window.pet 第三方拦截,缺 title/超尺寸警告。
func TestDiagnoseSlotGate(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "ui"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ui", "Card.tsx"),
		[]byte("import { Column } from \"mygo/ui\"\nexport default function Card() { return <Column /> }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := plugin.Parse([]byte(`{
		"id":"demo","version":"0.1.0","kind":"ui","inject":{"required":[]},
		"ui":{"apiVersion":2,"dir":"ui","entry":"Card","components":["Card"],
		"slots":[
			{"slot":"page.mian","component":"Card"},
			{"slot":"window.pet","component":"Card"},
			{"slot":"page.main","component":"Card"},
			{"slot":"chat.overlay.top_right","component":"Card","width":520},
			{"slot":"message.renderer","component":"Card","height":400}
		],"capabilities":[]}
	}`), dir)
	if err != nil {
		t.Fatal(err)
	}
	problems, warnings := check.Diagnose(m)
	joinedP := strings.Join(problems, "\n")
	for _, want := range []string{"page.mian", "不在宿主注册全集", "window.pet", "专用槽"} {
		if !strings.Contains(joinedP, want) {
			t.Fatalf("问题应含 %q:\n%s", want, joinedP)
		}
	}
	joinedW := strings.Join(warnings, "\n")
	for _, want := range []string{"未声明 title", "超浮列宽 360", "高预算 160"} {
		if !strings.Contains(joinedW, want) {
			t.Fatalf("警告应含 %q:\n%s", want, joinedW)
		}
	}
}
