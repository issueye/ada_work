package tsx

// 卡顿修复批5:reactive per-key 细粒度、ViewFuncProps 共享
// session、流畅软预算明示。基准与守卫同文件。

import (
	"fmt"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// fineGrainedSrc 是 30 字段+hint 的 A2UI 形态替身:每字段一段
// Dynamic,段重建计数进模块 builds;hint 独立文本段。
func fineGrainedSrc() string {
	var fields, segs strings.Builder
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&fields, "f%d: 'v%d', ", i, i)
		fmt.Fprintf(&segs, "<Dynamic>{() => { builds[%d]++; const v = state.f%d; return <Text>{v}</Text> }}</Dynamic>\n", i, i)
	}
	return `
import { Column, Text, Button, Dynamic, reactive } from "mygo/ui"
const builds = new Array(30).fill(0)
const state = reactive({ hint: "h0", ` + fields.String() + ` })
export function getBuilds() { return builds.join(",") }
export function resetBuilds() { for (let i = 0; i < 30; i++) builds[i] = 0 }
export default function App() {
  return (
    <Column>
      <Text>{state.hint}</Text>
      ` + segs.String() + `
      <Button onClick={() => { state.hint = state.hint + "x" }}>bumpHint</Button>
      <Button onClick={() => { state.f3 = state.f3 + "y" }}>setF3</Button>
      <Button onClick={() => { state.f3 = state.f3 }}>sameF3</Button>
    </Column>
  )
}
`
}

func buildsOf(t *testing.T, app *App) []int {
	t.Helper()
	raw, err := Call[string](app, "getBuilds")
	if err != nil {
		t.Fatalf("getBuilds: %v", err)
	}
	parts := strings.Split(raw, ",")
	out := make([]int, len(parts))
	for i, p := range parts {
		fmt.Sscanf(p, "%d", &out[i])
	}
	return out
}

// TestReactivePerKeyFineGrained:写 hint 不重建 30 字段段;
// 写 f3 只重建 f3 段;同值写不重建。旧单版本信号口径下
// 任一写整树 30 段全重建。
func TestReactivePerKeyFineGrained(t *testing.T) {
	app := New(Options{Source: fineGrainedSrc()})
	defer app.Close()
	tt := ui.NewTester(app.ViewFunc(), 400, 900)
	defer tt.Close()
	tt.Frame()
	if _, err := Call[any](app, "resetBuilds"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("bumpHint"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for i, n := range buildsOf(t, app) {
		if n != 0 {
			t.Fatalf("写 hint 不应重建字段段 f%d: builds=%v", i, buildsOf(t, app))
		}
	}
	if err := tt.Click("setF3"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	builds := buildsOf(t, app)
	for i, n := range builds {
		want := 0
		if i == 3 {
			want = 1
		}
		if n != want {
			t.Fatalf("写 f3 只应重建 f3 段: builds=%v", builds)
		}
	}
	if err := tt.Click("sameF3"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := buildsOf(t, app)[3]; got != 1 {
		t.Fatalf("同值写不应重建: f3 builds=%d", got)
	}
}

// TestViewFuncPropsSharedSession:50 个 props 实例共用一个
// session/realm(旧口径 50 个),props 各自隔离;卸载后
// session 关闭。
func TestViewFuncPropsSharedSession(t *testing.T) {
	app := New(Options{
		Entry: "Row.tsx",
		Modules: map[string]string{
			"Row.tsx": `
import { Text } from "mygo/ui"
export default function Row(props: any) {
  return <Text>{props.label}</Text>
}`,
		},
	})
	defer app.Close()
	view := func() {
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			for i := 0; i < 50; i++ {
				app.ViewFuncProps("Row.tsx", map[string]any{
					"label": fmt.Sprintf("row-%d", i),
				})()
			}
		})
	}
	tt := ui.NewTester(view, 400, 900)
	tt.Frame()
	if !tt.HasText("row-0") || !tt.HasText("row-49") {
		t.Fatalf("实例未全部挂载: %v", tt.Texts())
	}
	if n := app.sessionCountForTest(); n != 1 {
		t.Fatalf("50 实例应共享 1 个 session,实际 %d", n)
	}
	tt.Close()
	if n := app.sessionCountForTest(); n != 0 {
		t.Fatalf("卸载后共享 session 应关闭,实际 %d", n)
	}
}

// TestSoftBudgetReportsSlowTurn:超流畅预算明示不打断,
// 快轮次不报;硬上限仍打断(既有 TestSecurity 覆盖)。
func TestSoftBudgetReportsSlowTurn(t *testing.T) {
	slow := make(chan SlowTurn, 4)
	app := New(Options{
		Source: `
export function spin(ms: number): number {
  const end = Date.now() + ms
  let n = 0
  while (Date.now() < end) { n++ }
  return n
}`,
		Security: Security{
			ExecTimeout: 2 * time.Second,
			SoftBudget:  20 * time.Millisecond,
			OnSlow:      func(s SlowTurn) { slow <- s },
		},
	})
	defer app.Close()
	if _, err := Call[int](app, "spin", 1); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-slow:
		t.Fatalf("快轮次不应报慢: %+v", s)
	case <-time.After(60 * time.Millisecond):
	}
	n, err := Call[int](app, "spin", 90)
	if err != nil || n <= 0 {
		t.Fatalf("慢轮次应明示不打断并正常返回: n=%d err=%v", n, err)
	}
	select {
	case s := <-slow:
		if s.Budget != 20*time.Millisecond || s.Elapsed < s.Budget {
			t.Fatalf("慢报告不符: %+v", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("超流畅预算应经 OnSlow 明示")
	}
}

// BenchmarkReactiveHintBump30Fields 量倒计时式写 hint 一帧
// 成本(30 字段段在场)。
func BenchmarkReactiveHintBump30Fields(b *testing.B) {
	app := New(Options{Source: fineGrainedSrc()})
	defer app.Close()
	tt := ui.NewTester(app.ViewFunc(), 400, 900)
	defer tt.Close()
	tt.Frame()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := tt.Click("bumpHint"); err != nil {
			b.Fatal(err)
		}
		tt.Frame()
	}
}

// BenchmarkReactiveFieldSet30Fields 量单字段每键写一帧成本。
func BenchmarkReactiveFieldSet30Fields(b *testing.B) {
	app := New(Options{Source: fineGrainedSrc()})
	defer app.Close()
	tt := ui.NewTester(app.ViewFunc(), 400, 900)
	defer tt.Close()
	tt.Frame()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := tt.Click("setF3"); err != nil {
			b.Fatal(err)
		}
		tt.Frame()
	}
}

// BenchmarkViewFuncPropsMount50 量 50 个 message.renderer
// 形态实例挂载成本(共享 session 后模块只装载一次)。
func BenchmarkViewFuncPropsMount50(b *testing.B) {
	app := New(Options{
		Entry: "Row.tsx",
		Modules: map[string]string{
			"Row.tsx": `
import { Column, Row, Icon, Text, Show } from "mygo/ui"
export default function ReviewRow(props: any) {
  return (
    <Column>
      <Show when={props.review}>
        <Row>
          <Icon name="sparkles" />
          <Text>{props.label}</Text>
        </Row>
      </Show>
    </Column>
  )
}`,
		},
	})
	defer app.Close()
	view := func() {
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			for i := 0; i < 50; i++ {
				app.ViewFuncProps("Row.tsx", map[string]any{
					"label":  fmt.Sprintf("回顾 · 记住 %d 条", i),
					"review": map[string]any{"action": "remember"},
				})()
			}
		})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tt := ui.NewTester(view, 800, 900)
		tt.Frame()
		tt.Close()
	}
}
