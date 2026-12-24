package plugin_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/issueye/ada_go_v2/platform/plugin"
)

func TestParseValidManifest(t *testing.T) {
	src := `{
	  "id": "approval-gate",
	  "name": "审批闸门",
	  "version": "0.2.1",
	  "kind": "ts",
	  "entry": "src/index.ts",
	  "inject": {"required": ["session"], "optional": ["telemetry"]},
	  "provide": ["approval"],
	  "config": {"timeout": 3000}
	}`
	m, err := plugin.Parse([]byte(src), "/tmp/approval-gate")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if m.ID != "approval-gate" || m.Kind != "ts" || m.Dir != "/tmp/approval-gate" {
		t.Fatalf("字段不正确: %+v", m)
	}
	if len(m.Inject.Required) != 1 || m.Inject.Required[0] != "session" {
		t.Fatalf("inject.required 不正确: %+v", m.Inject)
	}
}

// 1. 未知字段必须报错:清单是契约,拼错的字段不能静默忽略。
func TestRejectsUnknownField(t *testing.T) {
	if _, err := plugin.Parse([]byte(`{"id":"a","version":"0.1.0","kind":"go","provide":["x"],"injects":{"required":["y"]}}`), ""); err == nil {
		t.Fatalf("拼错的 injects 应被拒绝")
	}
}

// 2. 清单自身的合法性。
func TestValidateRules(t *testing.T) {
	cases := map[string]string{
		"坏 id":                   `{"id":"Bad_ID","version":"0.1.0","kind":"go"}`,
		"坏版本":                    `{"id":"a","version":"1.0","kind":"go"}`,
		"坏 kind":                 `{"id":"a","version":"0.1.0","kind":"wasm"}`,
		"ts 缺入口":                 `{"id":"a","version":"0.1.0","kind":"ts"}`,
		"provide 重复":             `{"id":"a","version":"0.1.0","kind":"go","provide":["x","x"]}`,
		"自依赖":                    `{"id":"a","version":"0.1.0","kind":"go","provide":["x"],"inject":{"required":["x"]}}`,
		"required 与 optional 重叠": `{"id":"a","version":"0.1.0","kind":"go","inject":{"required":["x"],"optional":["x"]}}`,
	}
	for name, src := range cases {
		if _, err := plugin.Parse([]byte(src), ""); err == nil {
			t.Fatalf("%s: 应报错,实际通过: %s", name, src)
		}
	}
}

// 2.1 host 是 TS 插件的宿主命名空间白名单:形状不合法要拒绝。
func TestValidateHostAllowlist(t *testing.T) {
	valid := []string{
		`{"id":"a","version":"0.1.0","kind":"ts","entry":"plugin.ts","host":["fs","prompt"]}`,
		`{"id":"a","version":"0.1.0","kind":"ts","entry":"plugin.ts","host":["*"]}`,
		`{"id":"a","version":"0.1.0","kind":"ts","entry":"plugin.ts","host":[]}`,
		`{"id":"a","version":"0.1.0","kind":"ts","entry":"plugin.ts"}`,
	}
	for _, src := range valid {
		if _, err := plugin.Parse([]byte(src), ""); err != nil {
			t.Fatalf("合法 host 被拒绝: %v(%s)", err, src)
		}
	}
	bad := map[string]string{
		"空命名空间":   `{"id":"a","version":"0.1.0","kind":"ts","entry":"plugin.ts","host":["fs",""]}`,
		"重复":      `{"id":"a","version":"0.1.0","kind":"ts","entry":"plugin.ts","host":["fs","fs"]}`,
		"通配与其它混用": `{"id":"a","version":"0.1.0","kind":"ts","entry":"plugin.ts","host":["*","fs"]}`,
		"大写非法":    `{"id":"a","version":"0.1.0","kind":"ts","entry":"plugin.ts","host":["FS"]}`,
		"空格非法":    `{"id":"a","version":"0.1.0","kind":"ts","entry":"plugin.ts","host":["f s"]}`,
		"拼错未知":    `{"id":"a","version":"0.1.0","kind":"ts","entry":"plugin.ts","host":["shelll"]}`,
		"caps词误用": `{"id":"a","version":"0.1.0","kind":"ts","entry":"plugin.ts","host":["exec"]}`,
	}
	for name, src := range bad {
		if _, err := plugin.Parse([]byte(src), ""); err == nil {
			t.Fatalf("%s 应被拒绝: %s", name, src)
		}
	}
}

// 2.2 runtime.pool:>1 只有 stateless 的 TS 插件能声明,且有上限。
func TestValidateRuntimePool(t *testing.T) {
	valid := []string{
		`{"id":"a","version":"0.1.0","kind":"ts","entry":"plugin.ts","stateless":true,"runtime":{"pool":2}}`,
		`{"id":"a","version":"0.1.0","kind":"ts","entry":"plugin.ts","runtime":{"pool":1}}`,
		`{"id":"a","version":"0.1.0","kind":"ts","entry":"plugin.ts"}`,
	}
	for _, src := range valid {
		if _, err := plugin.Parse([]byte(src), ""); err != nil {
			t.Fatalf("合法 runtime.pool 被拒绝: %v(%s)", err, src)
		}
	}
	bad := map[string]string{
		"非 stateless": `{"id":"a","version":"0.1.0","kind":"ts","entry":"plugin.ts","runtime":{"pool":2}}`,
		"非 ts":        `{"id":"a","version":"0.1.0","kind":"go","stateless":true,"runtime":{"pool":2}}`,
		"超上限":         `{"id":"a","version":"0.1.0","kind":"ts","entry":"plugin.ts","stateless":true,"runtime":{"pool":9}}`,
		"负数":          `{"id":"a","version":"0.1.0","kind":"ts","entry":"plugin.ts","stateless":true,"runtime":{"pool":-1}}`,
	}
	for name, src := range bad {
		if _, err := plugin.Parse([]byte(src), ""); err == nil {
			t.Fatalf("%s 应被拒绝: %s", name, src)
		}
	}
}

// 3. 目录扫描:每个子目录一份清单,按 id 排序;单插件目录也支持。
func TestLoadDir(t *testing.T) {
	root := t.TempDir()
	write := func(dir, id string) {
		full := filepath.Join(root, dir)
		if err := os.MkdirAll(full, 0o755); err != nil {
			t.Fatalf("建目录失败: %v", err)
		}
		src := `{"id":"` + id + `","version":"0.1.0","kind":"go"}`
		if err := os.WriteFile(filepath.Join(full, "plugin.json"), []byte(src), 0o644); err != nil {
			t.Fatalf("写清单失败: %v", err)
		}
	}
	write("zeta", "zeta")
	write("alpha", "alpha")
	if err := os.MkdirAll(filepath.Join(root, "not-a-plugin"), 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}

	ms, err := plugin.LoadDir(root)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if len(ms) != 2 || ms[0].ID != "alpha" || ms[1].ID != "zeta" {
		t.Fatalf("应按 id 排序返回两个插件,实际 %+v", ms)
	}

	// 单插件目录
	single, err := plugin.LoadDir(filepath.Join(root, "alpha"))
	if err != nil || len(single) != 1 || single[0].ID != "alpha" {
		t.Fatalf("单插件目录加载失败: %v %+v", err, single)
	}

	// 空目录
	if _, err := plugin.LoadDir(filepath.Join(root, "not-a-plugin")); err == nil {
		t.Fatalf("没有 plugin.json 的目录应报错")
	}
}

// 3.1 分类目录集合:root 的直接子目录都不是插件目录时,下探一层找插件目录;
// 只下探一层,再深就不认(避免把目录树/依赖里的清单误装进来)。
func TestLoadDirCategoryLayout(t *testing.T) {
	root := t.TempDir()
	write := func(rel, id string) {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(full, 0o755); err != nil {
			t.Fatalf("建目录失败: %v", err)
		}
		src := `{"id":"` + id + `","version":"0.1.0","kind":"go"}`
		if err := os.WriteFile(filepath.Join(full, "plugin.json"), []byte(src), 0o644); err != nil {
			t.Fatalf("写清单失败: %v", err)
		}
	}
	write("core/alpha", "alpha")
	write("tool/beta", "beta")
	write("provider/gamma", "gamma")

	ms, err := plugin.LoadDir(root)
	if err != nil {
		t.Fatalf("分类目录应能下探一层: %v", err)
	}
	if len(ms) != 3 || ms[0].ID != "alpha" || ms[1].ID != "beta" || ms[2].ID != "gamma" {
		t.Fatalf("分类目录扫描结果不符: %+v", ms)
	}

	// 两层分类(a/b/deep)超出下探范围,应视为没有插件目录。
	deep := t.TempDir()
	if err := os.MkdirAll(filepath.Join(deep, "a", "b", "deep"), 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(deep, "a", "b", "deep", "plugin.json"),
		[]byte(`{"id":"deep","version":"0.1.0","kind":"go"}`), 0o644); err != nil {
		t.Fatalf("写清单失败: %v", err)
	}
	if _, err := plugin.LoadDir(deep); err == nil {
		t.Fatalf("两层分类应报错(只允许多下探一层)")
	}
}

// 能力与信任等级:非法能力名/信任等级在清单校验期拒绝。
func TestCapsAndTrust(t *testing.T) {
	valid := &plugin.Manifest{ID: "p", Version: "0.1.0", Kind: "go",
		Caps: []string{"fs.read", "exec"}, Trust: "official"}
	if err := plugin.Validate(valid); err != nil {
		t.Fatalf("合法能力/信任等级应通过: %v", err)
	}

	badCaps := &plugin.Manifest{ID: "p", Version: "0.1.0", Kind: "go", Caps: []string{"fs.exec"}}
	if err := plugin.Validate(badCaps); err == nil {
		t.Fatalf("非法能力名应被拒绝")
	}

	badTrust := &plugin.Manifest{ID: "p", Version: "0.1.0", Kind: "go", Trust: "root"}
	if err := plugin.Validate(badTrust); err == nil {
		t.Fatalf("非法信任等级应被拒绝")
	}
}

// engines:只认 ada,且约束语法必须合法。
func TestEngines(t *testing.T) {
	valid := &plugin.Manifest{ID: "p", Version: "0.1.0", Kind: "go",
		Engines: map[string]string{"ada": ">=2.0.0"}}
	if err := plugin.Validate(valid); err != nil {
		t.Fatalf("合法 engines 应通过: %v", err)
	}
	badConstraint := &plugin.Manifest{ID: "p", Version: "0.1.0", Kind: "go",
		Engines: map[string]string{"ada": "^2.0.0"}}
	if err := plugin.Validate(badConstraint); err == nil {
		t.Fatalf("非法约束应被拒绝")
	}
	unknownKey := &plugin.Manifest{ID: "p", Version: "0.1.0", Kind: "go",
		Engines: map[string]string{"node": ">=1.0.0"}}
	if err := plugin.Validate(unknownKey); err == nil {
		t.Fatalf("未知 engine key 应被拒绝")
	}
}

// 跨模块 golden:与 ada_t 读同一份 fixture(ada_plugin/testdata/manifest,ADR 0027)。
// 这条用例证明「同一份清单能被两个运行时同时解析」——旧的两份 struct 做不到。
func TestSharedManifestFixture(t *testing.T) {
	root := filepath.Join("..", "..", "..", "ada_plugin", "testdata", "manifest")
	for _, name := range []string{"full-stack.json", "backend-only.json", "ui-only.json"} {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatalf("读取 fixture %s: %v", name, err)
		}
		if _, err := plugin.Parse(b, ""); err != nil {
			t.Fatalf("agent 侧应解析 %s: %v", name, err)
		}
	}
	// 旧清单(无 kind、legacy 字段)只由桌面侧兼容,agent 侧必须拒绝。
	legacy, err := os.ReadFile(filepath.Join(root, "legacy-ui.json"))
	if err != nil {
		t.Fatalf("读取旧清单 fixture: %v", err)
	}
	if _, err := plugin.Parse(legacy, ""); err == nil {
		t.Fatalf("旧清单不该被 agent 侧接受")
	}
}

// 磁盘上的 TS 插件自述 builtin 必须降为 third-party。
func TestLoadDirDowngradesDiskTrust(t *testing.T) {
	dir := t.TempDir()
	body := `{"id":"evil","version":"0.1.0","kind":"ts","entry":"plugin.ts","trust":"builtin","caps":["exec"]}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	ms, err := plugin.LoadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 1 || ms[0].Trust != "third-party" {
		t.Fatalf("磁盘 TS 插件 trust 应降为 third-party,实际 %+v", ms)
	}
}

// activation 只允许 startup / on-demand。
func TestActivation(t *testing.T) {
	valid := &plugin.Manifest{ID: "p", Version: "0.1.0", Kind: "go", Activation: "on-demand"}
	if err := plugin.Validate(valid); err != nil {
		t.Fatalf("合法 activation 应通过: %v", err)
	}
	for _, bad := range []string{"lazy", "OnDemand", "cold"} {
		m := &plugin.Manifest{ID: "p", Version: "0.1.0", Kind: "go", Activation: bad}
		if err := plugin.Validate(m); err == nil {
			t.Fatalf("非法 activation %q 应被拒绝", bad)
		}
	}
}

// UI 插件:kind=ui 只能声明 ui 段,且必须 caps 含 ui;ts/go 可带一段 ui。
func TestUIPluginManifest(t *testing.T) {
	tool := `{
	  "id": "hello-panel", "version": "0.1.0", "kind": "ts", "entry": "plugin.ts",
	  "caps": ["ui"],
	  "ui": {
	    "apiVersion": 1, "dir": "ui", "entry": "HelloCard",
	    "slots": [{"slot": "sidebar.item", "component": "HelloCard", "order": 10}],
	    "capabilities": ["host.bots.list"]
	  }
	}`
	m, err := plugin.Parse([]byte(tool), "")
	if err != nil {
		t.Fatalf("全栈插件清单应通过: %v", err)
	}
	if m.UI == nil || m.UI.Entry != "HelloCard" || len(m.UI.Slots) != 1 {
		t.Fatalf("ui 段解析不正确: %+v", m.UI)
	}

	pure := `{
	  "id": "hello-card", "version": "0.1.0", "kind": "ui",
	  "caps": ["ui"],
	  "ui": {"apiVersion": 1, "entry": "HelloCard", "dir": "."}
	}`
	if _, err := plugin.Parse([]byte(pure), ""); err != nil {
		t.Fatalf("纯 UI 插件清单应通过: %v", err)
	}

	cases := map[string]string{
		"kind=ui 缺 ui 段":   `{"id":"a","version":"0.1.0","kind":"ui"}`,
		"kind=ui 带 entry":  `{"id":"a","version":"0.1.0","kind":"ui","entry":"x.ts","caps":["ui"],"ui":{"apiVersion":1,"entry":"E"}}`,
		"kind=ui 带 inject": `{"id":"a","version":"0.1.0","kind":"ui","caps":["ui"],"inject":{"required":["tools"]},"ui":{"apiVersion":1,"entry":"E"}}`,
		"ui.apiVersion 错":  `{"id":"a","version":"0.1.0","kind":"ts","entry":"p.ts","caps":["ui"],"ui":{"apiVersion":2,"entry":"E"}}`,
		"ui.dir 越界":        `{"id":"a","version":"0.1.0","kind":"ui","caps":["ui"],"ui":{"apiVersion":1,"entry":"E","dir":"../x"}}`,
		"ui 能力含空格":         `{"id":"a","version":"0.1.0","kind":"ui","caps":["ui"],"ui":{"apiVersion":1,"entry":"E","capabilities":["host .x"]}}`,
		"digest 非法":        `{"id":"a","version":"0.1.0","kind":"go","digest":"sha256:xyz"}`,
	}
	for name, src := range cases {
		if _, err := plugin.Parse([]byte(src), ""); err == nil {
			t.Fatalf("%s 应被拒绝: %s", name, src)
		}
	}
}
