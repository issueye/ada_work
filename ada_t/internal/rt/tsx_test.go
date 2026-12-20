package rt_test

// TSX（路线 A）端到端：真实 moejs 解释 RenderPlan、事件、props 与 HMR。

import (
	"testing"

	"github.com/issueye/ada_t/backend/headless"
	"github.com/issueye/ada_t/internal/compile"
	"github.com/issueye/ada_t/internal/rt"
)

const tsxCounterV1 = `import { reactive, computed } from 'ada:surface'

export default {
  name: 'TsxCounter',
  setup(props, ctx) {
    const state = reactive({ n: 0 })
    const display = computed(() => String(state.n))
    function inc() { state.n++ }
    return { state, display, inc }
  },
}

export const template = (
  <Column gap="8">
    <Text class="num">{display}</Text>
    <PrimaryButton a-on:click={inc}>Plus</PrimaryButton>
    <Text>{$t('note')}</Text>
  </Column>
)

export const style = "\n.num { font-size: 24; bold: true; }\n"
export const i18n = { "zh-CN": { "note": "原始文案" } }
`

const tsxCounterV2 = `import { reactive, computed } from 'ada:surface'

export default {
  name: 'TsxCounter',
  setup(props, ctx) {
    const state = reactive({ n: 0 })
    const display = computed(() => String(state.n))
    function inc() { state.n++ }
    return { state, display, inc }
  },
}

export const template = (
  <Column gap="8">
    {/* 只改外观：模板、样式、文案都变，脚本不变 */}
    <Text class="num">{display}</Text>
    <PrimaryButton a-on:click={inc}>Plus patched</PrimaryButton>
    <Text>{$t('note')}</Text>
  </Column>
)

export const style = "\n.num { font-size: 30; bold: true; }\n"
export const i18n = { "zh-CN": { "note": "新文案" } }
`

const tsxCounterV3 = `import { reactive, computed } from 'ada:surface'

export default {
  name: 'TsxCounter',
  setup(props, ctx) {
    const state = reactive({ n: 7 })
    const display = computed(() => String(state.n))
    function inc() { state.n++ }
    return { state, display, inc }
  },
}

export const template = (
  <Column gap="8">
    <Text class="num">{display}</Text>
    <PrimaryButton a-on:click={inc}>Plus patched</PrimaryButton>
    <Text>{$t('note')}</Text>
  </Column>
)

export const style = "\n.num { font-size: 30; bold: true; }\n"
export const i18n = { "zh-CN": { "note": "新文案" } }
`

func TestTSXEndToEndAndHMR(t *testing.T) {
	pkg := mustCompile(t, "TsxCounter.tsx", map[string]string{"TsxCounter.tsx": tsxCounterV1})
	b := headless.New()
	r, err := rt.New(pkg, rt.Options{
		Logf:   func(string, ...any) {},
		Locale: "zh-CN",
		OnTree: b.Apply,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	b.SetDispatch(func(_ string, hid string, payload any) { r.Fire(hid, payload) })
	if _, err := r.MountWindow("main", "TsxCounter", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		tree := b.Tree("main")
		return tree != nil && findTagID(tree, "Text", "0") != "" && findTagID(tree, "Text", "原始文案") != ""
	}, "TSX 首帧（计算属性 + i18n）")

	id := findTagID(b.Tree("main"), "PrimaryButton", "")
	if id == "" || !b.Fire("main", id, "click", nil) {
		t.Fatalf("找不到/无法点击 PrimaryButton:\n%s", b.Tree("main").Dump())
	}
	waitFor(t, func() bool { return findTagID(b.Tree("main"), "Text", "1") != "" }, "点击后 state/计算属性更新")
	// 再点一次，保留为 n=2；外观变更后这个内部状态必须还在。
	id = findTagID(b.Tree("main"), "PrimaryButton", "")
	if !b.Fire("main", id, "click", nil) {
		t.Fatal("第二次点击派发失败")
	}
	waitFor(t, func() bool { return findTagID(b.Tree("main"), "Text", "2") != "" }, "第二次点击")

	// 模板/样式/i18n 同时变化 → data-only HMR：只换 RenderPlan/样式/文案，实例状态保留。
	pkg2 := mustCompile(t, "TsxCounter.tsx", map[string]string{"TsxCounter.tsx": tsxCounterV2})
	if err := r.HotReload(pkg2); err != nil {
		t.Fatalf("data-only HotReload: %v", err)
	}
	waitFor(t, func() bool {
		tree := b.Tree("main")
		return tree != nil && findTagID(tree, "PrimaryButton", "Plus patched") != "" && findTagID(tree, "Text", "新文案") != ""
	}, "TSX 外观热更新")
	if findTagID(b.Tree("main"), "Text", "2") == "" {
		t.Fatalf("仅外观变更后组件状态丢失:\n%s", b.Tree("main").Dump())
	}

	// 脚本变化 → 重新 adopt，setup 重跑（初始值回到 0 而不是旧 2）。
	pkg3 := mustCompile(t, "TsxCounter.tsx", map[string]string{"TsxCounter.tsx": tsxCounterV3})
	if err := r.HotReload(pkg3); err != nil {
		t.Fatalf("script HotReload: %v", err)
	}
	waitFor(t, func() bool {
		tree := b.Tree("main")
		return tree != nil && findTagID(tree, "Text", "7") != "" && findTagID(tree, "Text", "新文案") != ""
	}, "TSX 脚本热更新应重跑 setup")
}

func TestTSXChildComponentPropsAndEvents(t *testing.T) {
	files := map[string]string{
		"Parent.tsx": `import Child from './Child'
import { reactive } from 'ada:surface'
export default {
  name: 'Parent',
  components: { Child },
  setup() {
    const state = reactive({ n: 0 })
    function onBump() { state.n++ }
    return { state, onBump }
  },
}
export const template = (
  <Column>
    <Child a-prop:value={state.n} a-on:bump={onBump} />
    <Text>parent:{state.n}</Text>
  </Column>
)
`,
		"Child.tsx": `export default {
  name: 'Child',
  setup(props, ctx) {
    function bump() { ctx.emit('bump') }
    return { bump }
  },
}
export const template = (
  <Row>
    <Text>child:{props.value}</Text>
    <Button a-on:click={bump}>Bump</Button>
  </Row>
)
`,
	}
	pkg := mustCompile(t, "Parent.tsx", files, compile.Options{Entry: "Parent"})
	b := headless.New()
	r, err := rt.New(pkg, rt.Options{Logf: func(string, ...any) {}, OnTree: b.Apply})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	b.SetDispatch(func(_ string, hid string, payload any) { r.Fire(hid, payload) })
	if _, err := r.MountWindow("main", "Parent", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		tree := b.Tree("main")
		return tree != nil && findTagID(tree, "Text", "child:0") != "" && findTagID(tree, "Text", "parent:0") != ""
	}, "父子组件首帧")
	id := findTagID(b.Tree("main"), "Button", "")
	if id == "" || !b.Fire("main", id, "click", nil) {
		t.Fatal("子组件按钮点击失败")
	}
	waitFor(t, func() bool {
		tree := b.Tree("main")
		return findTagID(tree, "Text", "child:1") != "" && findTagID(tree, "Text", "parent:1") != ""
	}, "子 → 父事件与动态 props 更新")
}
