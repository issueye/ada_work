package compile

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/issueye/ada_t/internal/templatec"
)

const counterTSX = `import { reactive, computed, watch } from 'ada:surface'
import { fmt } from './util'

export const template = (
  <Column fill center gap="12">
    <Text font-size="40" bold>{display}</Text>
    <PrimaryButton a-on:click={inc}>Increment</PrimaryButton>
    <TextInput a-model={state.who} placeholder="Ada" />
    <Text a-if={state.who !== ''}>你好, {state.who}!</Text>
    <Row a-for="log, i in state.log" a-key={log} gap="4">
      <Text color="gray">{i}: {log}</Text>
    </Row>
  </Column>
)

export const style = ` + "`" + `
.hero { font-size: 44; bold: true; color: #2f6fed; }
` + "`" + `

export const i18n = {
  "zh-CN": { "zero": "零", "hello": "你好" }
}

export default {
  name: 'Counter',
  setup(props, ctx) {
    const state = reactive({ n: 0, who: '', log: [] as string[] })
    const display = computed(() => state.n === 0 ? ctx.t('zero') : fmt(state.n))
    watch(() => state.n, (nv: number) => ctx.log('n ->', nv))
    function inc() { state.n++ }
    return { state, display, inc }
  },
}
`

func TestCompileTSXBasic(t *testing.T) {
	pkg, err := CompileFiles("Counter.tsx", map[string]string{"Counter.tsx": counterTSX, "util.ts": utilTS}, Options{})
	if err != nil {
		t.Fatalf("编译失败: %v", err)
	}
	if pkg.Entry != "Counter" || len(pkg.Components) != 1 {
		t.Fatalf("entry=%q comps=%d", pkg.Entry, len(pkg.Components))
	}
	c := pkg.Components[0]
	if c.Name != "Counter" || !c.HasScript || c.Module != "Counter.tsx.js" {
		t.Fatalf("组件元数据异常: %+v", c)
	}
	if _, ok := pkg.Modules["Counter.tsx.js"]; !ok {
		t.Fatalf("缺组件模块: %v", keys(pkg.Modules))
	}
	if _, ok := pkg.Resolve("Counter.tsx.js", "./util"); !ok {
		t.Fatal("相对 util.ts 解析失败")
	}
	if got, ok := pkg.Resolve("Counter.tsx.js", "./Counter"); !ok || got != "Counter.tsx.js" {
		t.Fatalf("组件解析: %q %v", got, ok)
	}
	if c.Style == nil || c.Style["hero"]["font-size"] != float64(44) {
		t.Fatalf("style=%v", c.Style)
	}
	if c.I18n["zh-CN"]["zero"] != "零" {
		t.Fatalf("i18n=%v", c.I18n)
	}
	if strings.Contains(string(c.Script), "export const template") || strings.Contains(string(c.Script), "createElement") {
		t.Fatalf("脚本里不应残留 JSX/元数据:\n%s", c.Script)
	}
	var plan templatec.Plan
	if err := json.Unmarshal(c.Plan, &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Component != "Counter" || plan.Root.Tag != "Column" || len(plan.Root.Children) != 5 {
		t.Fatalf("plan 形状不对: %+v", plan.Root)
	}
	if plan.Root.Children[0].Tag != "Text" || len(plan.Root.Children[0].Parts) == 0 || plan.Root.Children[0].Parts[0].E == nil {
		t.Fatalf("动态文本未降级: %+v", plan.Root.Children[0])
	}
	// 构建产物可复原。
	out := t.TempDir()
	if _, err := pkg.Build(out); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(out); err != nil {
		t.Fatal(err)
	}
	built, err := ParseBuilt(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(built.Components) != 1 || built.Components[0].Module != "Counter.tsx.js" {
		t.Fatalf("ParseBuilt=%+v", built.Components)
	}
	if _, ok := built.Modules["Counter.tsx.js"]; !ok {
		t.Fatalf("预编译模块丢失: %v", keys(built.Modules))
	}
}

func TestCompileDirTSX(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "Counter.tsx"), []byte(counterTSX), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "util.ts"), []byte(utilTS), 0o644)
	pkg, err := CompileDir(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Entry != "Counter" || len(pkg.Modules) != 2 {
		t.Fatalf("entry=%q modules=%v", pkg.Entry, keys(pkg.Modules))
	}
}

func mustTSX(t *testing.T, name, body string) *Package {
	t.Helper()
	pkg, err := CompileFiles(name+".tsx", map[string]string{name + ".tsx": body}, Options{})
	if err != nil {
		t.Fatalf("编译 %s.tsx 失败: %v", name, err)
	}
	return pkg
}

func planOf(t *testing.T, pkg *Package) *templatec.Plan {
	t.Helper()
	var p templatec.Plan
	if err := json.Unmarshal(pkg.Components[0].Plan, &p); err != nil {
		t.Fatal(err)
	}
	return &p
}

func TestTSXJSXLowering(t *testing.T) {
	pkg := mustTSX(t, "App", `export const template = (
  <Column gap={state.gap} a-bind:padding={state.pad} class="shell">
    {/* 顶层注释不产生节点 */}
    <Text>你好 &amp; {state.name}!</Text>
    <Text
      a-if={state.name !== ''}
      color={state.color}
    >
      多行
      文本
    </Text>
    <Button a-on:click={inc}>加一</Button>
    <Child count={state.count} label="固定值" a-prop:extra={state.extra} />
    <Row a-for="item, i in state.items" a-key={item.id}>
      <Text>{i}: {item.name}</Text>
    </Row>
  </Column>
)`)
	p := planOf(t, pkg)
	root := p.Root
	if root.Tag != "Column" || root.Attrs["class"] != nil || len(root.Class) != 1 || root.Class[0] != "shell" {
		t.Fatalf("根静态属性/class 异常: %+v", root)
	}
	if root.Binds["gap"] == nil || root.Binds["padding"] == nil {
		t.Fatalf("普通 JSX 表达式与 a-bind 都应成为动态属性: %+v", root.Binds)
	}
	if len(root.Children) != 5 {
		t.Fatalf("子节点数=%d(注释不应产生节点)", len(root.Children))
	}
	text := root.Children[0]
	if text.Tag != "Text" || len(text.Parts) != 3 || text.Parts[0].V != "你好 & " || text.Parts[1].E == nil || text.Parts[2].V != "!" {
		t.Fatalf("文本/实体/插值降级异常: %+v", text.Parts)
	}
	cond := root.Children[1]
	if cond.K != "if" || len(cond.Branches) != 1 || cond.Branches[0].Cond == nil {
		t.Fatalf("a-if 未归一化为分支: %+v", cond)
	}
	condEl := cond.Branches[0].Children[0]
	if condEl.Binds["color"] == nil || condEl.Parts[0].V != "多行 文本" {
		t.Fatalf("多行文本或动态 color 异常: %+v", condEl)
	}
	btn := root.Children[2]
	if len(btn.On) != 1 || btn.On[0].Ev != "click" || btn.On[0].Action.T != "path" || len(btn.Children) != 1 || len(btn.Children[0].Parts) != 1 || btn.Children[0].Parts[0].V != "加一" {
		t.Fatalf("事件/标签文本异常: %+v", btn)
	}
	child := root.Children[3]
	if child.K != "comp" || child.Name != "Child" || child.Props["count"] == nil || child.Props["extra"] == nil || child.Attrs["label"] != "固定值" {
		t.Fatalf("组件 props 降级异常: %+v", child)
	}
	loop := root.Children[4]
	if loop.K != "for" || loop.Item != "item" || loop.Index != "i" || loop.Key == nil || loop.Src == nil {
		t.Fatalf("a-for/a-key 降级异常: %+v", loop)
	}
	inner := loop.Children[0].Children[0]
	if inner.Tag != "Text" || len(inner.Parts) != 3 || inner.Parts[0].E == nil || inner.Parts[1].V != ": " || inner.Parts[2].E == nil {
		t.Fatalf("循环内插值异常: %+v", inner.Parts)
	}
}

func TestTSXStyleI18nAndPureComponent(t *testing.T) {
	src := "export const template = (<Column><Text class=\"hint\">{state.hint}</Text></Column>)\n" +
		"export const style = `\n.hint { font-size: 12; color: #666666; }\n`\n" +
		"export const i18n = { \"zh-CN\": { \"hi\": \"你好 {0}\" } }\n"
	pkg := mustTSX(t, "Pure", src)
	c := pkg.Components[0]
	if c.Name != "Pure" || c.HasScript || c.Style["hint"]["font-size"] != float64(12) || c.I18n["zh-CN"]["hi"] == "" {
		t.Fatalf("纯组件异常: %+v", c)
	}
	if string(c.Script) != "export default { name: \"Pure\" }\n" {
		t.Fatalf("纯组件占位脚本=%q", c.Script)
	}
	if c.Module != "Pure.tsx.js" || pkg.Modules[c.Module] == nil {
		t.Fatalf("纯组件模块=%q", c.Module)
	}
}

func TestTSXStandardSyntaxAndMetadataStripping(t *testing.T) {
	// 生成物应当同时是 esbuild 能识别的标准 TSX。
	res := api.Transform(counterTSX, api.TransformOptions{Loader: api.LoaderTSX, Sourcefile: "Counter.tsx"})
	if len(res.Errors) > 0 {
		t.Fatalf("不是合法 TSX: %v", res.Errors)
	}
	// 改外观不改变剥离后的脚本；这是模板 HMR 保留实例状态的前提。
	base := mustTSX(t, "Stable", `import { ref } from 'ada:surface'
export default { name: 'Stable', setup() { const n = ref(0); return { n } } }
export const template = (<Column><Text>{n}</Text></Column>)
export const style = ".n { font-size: 12; }"
export const i18n = { "zh-CN": { "k": "v" } }
`)
	changed := mustTSX(t, "Stable", `import { ref } from 'ada:surface'
export default { name: 'Stable', setup() { const n = ref(0); return { n } } }
export const template = (<Row gap="4"><PrimaryButton>Change {n}</PrimaryButton></Row>)
export const style = ".n { font-size: 14; }"
export const i18n = { "zh-CN": { "k": "新文案" } }
`)
	if !bytes.Equal(base.Components[0].Script, changed.Components[0].Script) {
		t.Fatalf("仅外观变更时脚本应逐字节不变\nbase:\n%s\nchanged:\n%s", base.Components[0].Script, changed.Components[0].Script)
	}
	if bytes.Equal(base.Components[0].Plan, changed.Components[0].Plan) {
		t.Fatal("模板变更后 Plan 应变化")
	}
}

func TestTSXDiagnosticsUseSourceCoordinates(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []string
	}{
		{
			"missing_template",
			"import { reactive } from 'ada:surface'\nconst state = reactive({ n: 0 })\nexport default { name: 'X' }\n",
			[]string{"X.tsx:", "EUISTRUCT 1:1", "缺少必需的 export const template"},
		},
		{
			"unknown_tag",
			"export const template = (\n  <Column>\n    <div>bad</div>\n  </Column>\n)\n",
			[]string{"X.tsx:", "EUITEMPLATE 3:", "未知标签 <div>"},
		},
		{
			"security_onclick",
			"export const template = (\n  <Column>\n    <Button onClick={inc}>bad</Button>\n  </Column>\n)\n",
			[]string{"X.tsx:", "EUISECURITY 3:", "on* 属性被禁止"},
		},
		{
			"spread_attr",
			"export const template = (\n  <Column>\n    <Text {...state.attrs}>x</Text>\n  </Column>\n)\n",
			[]string{"X.tsx:", "EUITEMPLATE 3:", "展开属性"},
		},
		{
			"fragment_root",
			"export const template = (\n  <>\n    <Text>x</Text>\n  </>\n)\n",
			[]string{"X.tsx:", "EUISTRUCT 2:", "不支持 <>…</>"},
		},
		{
			"unsupported_dynamic_attr",
			"export const template = (\n  <Text\n    foo={bar}\n  >x</Text>\n)\n",
			[]string{"X.tsx:", "EUITEMPLATE 3:", "不支持动态属性 \"foo\""},
		},
		{
			"restricted_child_expr",
			"export const template = (\n  <Column>\n    <Text>{new Date()}</Text>\n  </Column>\n)\n",
			[]string{"X.tsx:", "EUIEXPR 3:", "插值表达式错误"},
		},
		{
			"restricted_attr_expr",
			"export const template = (\n  <Column>\n    <Button a-on:click={state.n++}>x</Button>\n  </Column>\n)\n",
			[]string{"X.tsx:", "EUIEXPR 3:"},
		},
		{
			"mismatched_close",
			"export const template = (\n  <Column>\n    <Text>x</Row>\n  </Column>\n)\n",
			[]string{"X.tsx:", "EUITEMPLATE 3:", "不匹配"},
		},
		{
			"empty_expression",
			"export const template = (\n  <Column>\n    <Text>{}</Text>\n  </Column>\n)\n",
			[]string{"X.tsx:", "EUITEMPLATE 3:", "空的 JSX 表达式"},
		},
		{
			"template_not_jsx",
			"export const template = getTemplate()\n",
			[]string{"X.tsx:", "EUITEMPLATE 1:", "template 必须是静态 JSX"},
		},
		{
			"duplicate_template",
			"export const template = (<Column/>)\nexport const template = (<Row/>)\n",
			[]string{"X.tsx:", "EUISTRUCT 2:", "重复的 export const template"},
		},
		{
			"style_not_literal",
			"export const template = (<Column/>)\nexport const style = getStyle()\n",
			[]string{"X.tsx:", "EUITEMPLATE 2:", "必须是字符串或模板字符串"},
		},
		{
			"style_interpolation",
			"export const template = (<Column/>)\nexport const style = `.x { font-size: ${size}; }`\n",
			[]string{"X.tsx:", "EUITEMPLATE 2:", "不支持 ${} 插值"},
		},
		{
			"invalid_i18n",
			"export const template = (<Column/>)\nexport const i18n = { \"zh-CN\": { \"k\": \"v\" } }\nexport default { setup() { const = 1 } }\n",
			[]string{"X.tsx:", "ESBUILD", "X.tsx:3:"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileFiles("X.tsx", map[string]string{"X.tsx": tc.src}, Options{})
			if err == nil {
				t.Fatal("应当报错")
			}
			msg := err.Error()
			for _, want := range tc.want {
				if !strings.Contains(msg, want) {
					t.Fatalf("错误缺少 %q:\n%s", want, msg)
				}
			}
		})
	}
}

func TestTSXScriptAndStyleCoordinates(t *testing.T) {
	_, err := CompileFiles("Script.tsx", map[string]string{"Script.tsx": `import { reactive } from 'ada:surface'
export const template = (<Column><Text>{state.n}</Text></Column>)
export const style = ` + "`" + `
.x { color: #abc; }
` + "`" + `
export default {
  name: 'Script',
  setup() {
    const = 1
  },
}
`}, Options{})
	if err == nil || !strings.Contains(err.Error(), "Script.tsx:9:") || strings.Contains(err.Error(), "Script.tsx.js:") {
		t.Fatalf("脚本错误应指向原始第 9 行: %v", err)
	}

	_, err = CompileFiles("Style.tsx", map[string]string{"Style.tsx": "export const template = (<Text class=\"x\">x</Text>)\n\nexport const style = `\n.x {\n  color: #12;\n}\n`\n"}, Options{})
	if err == nil || !strings.Contains(err.Error(), "Style.tsx:5:") || !strings.Contains(err.Error(), "EUISTYLE") {
		t.Fatalf("样式错误应指向原始第 5 行: %v", err)
	}

	_, err = CompileFiles("I18n.tsx", map[string]string{"I18n.tsx": "export const template = (<Column/>)\nexport const i18n = { \"zh-CN\": { \"k\": 1 } }\n"}, Options{})
	if err == nil || !strings.Contains(err.Error(), "I18n.tsx") || !strings.Contains(err.Error(), "i18n") {
		t.Fatalf("非法 i18n 应报错: %v", err)
	}

	pkg := mustTSX(t, "Warn", "export const template = (\n  <Column>\n    <Text a-for=\"x in xs\">{x}</Text>\n  </Column>\n)\n")
	if len(pkg.Warnings) != 1 || !strings.Contains(pkg.Warnings[0], "Warn.tsx:3:") || !strings.Contains(pkg.Warnings[0], "a-key") {
		t.Fatalf("TSX 告警应使用源文件第 3 行: %v", pkg.Warnings)
	}
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
