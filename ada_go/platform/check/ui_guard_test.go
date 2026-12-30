package check

import (
	"strings"
	"testing"
)

// 守卫拦截面:任意圆角/阴影类/style shadow/onClick 无 role 都报问题,
// 字号低于 12 只提示;合规写法与注释/文案提及不误报。
func TestGuardUISource(t *testing.T) {
	src := `import { Button, Column, Row, Text } from "mygo/ui"
// 注释里提 rounded-[12px] 与 shadow 不算违规
export default function Card() {
  return (
    <Column class="gap-2 p-3 rounded-[12px] shadow-md bg-panel">
      <Text class="text-[11px] text-muted">说明</Text>
      <Row onClick={() => {}} class="py-1 px-2 rounded-md hover:bg-fill-hover"><Text class="text-[13px]">行</Text></Row>
      <Row role="button" onClick={() => {}} class="py-1 px-2"><Text class="text-[13px]">缺 focusable/label</Text></Row>
      <Row role="button" focusable label="合规行" onClick={() => {}} class="py-1 px-2 rounded-md"><Text class="text-[12px]">合规</Text></Row>
      <Button onClick={() => {}}>真按钮无 role 不报</Button>
      <TextInput placeholder="只有占位" value={x} onChange={(v) => {}} />
      <TextInput label="名称" placeholder="名称" value={x} onChange={(v) => {}} />
      <Column style={{ shadow: { y: 2, blur: 8 }, borderRadius: 10 }} />
      <Column class="rounded-full shadow-none text-[12px]" />
    </Column>
  )
}
`
	problems, warnings := guardUISource("ui/Card.tsx", src)
	joined := strings.Join(problems, "\n")
	for _, want := range []string{"rounded-[12px]", "shadow-md", "onClick 无 role", "style shadow", "borderRadius 10"} {
		if !strings.Contains(joined, want) {
			t.Errorf("守卫应拦截 %q:\n%s", want, joined)
		}
	}
	if n := strings.Count(joined, "rounded-[12px]"); n != 1 {
		t.Errorf("注释里的 rounded-[12px] 不应误报,实际 %d 处:\n%s", n, joined)
	}
	wjoined := strings.Join(warnings, "\n")
	for _, want := range []string{"text-[11px]", "缺 focusable 或 label", "<TextInput> 缺 label"} {
		if !strings.Contains(wjoined, want) {
			t.Errorf("守卫应提示 %q:\n%s", want, wjoined)
		}
	}
	if n := strings.Count(wjoined, "缺 label"); n != 1 {
		t.Errorf("带 label 的输入框不应提示,实际 %d 处:\n%s", n, wjoined)
	}
	if strings.Contains(joined, "text-[11px]") {
		t.Errorf("字号下限只提示不拦截:\n%s", joined)
	}
}

// 豁免机制:文件头标记豁免全文件圆角/阴影,行级标记只豁免该行,
// 无理由标记不生效;字号与 role 不在豁免范围。
func TestGuardUIExempt(t *testing.T) {
	file := `// ada-ui-exempt: pet 圆润外观单列豁免
import { Column, Row, Text } from "mygo/ui"
export default function Pet() {
  return <Column class="rounded-[14px]" style={{ shadow: { y: 1, blur: 2 } }}>
    <Text class="text-[11px]">小字仍提示</Text>
    <Row onClick={() => {}}><Text class="text-[12px]">无 role 仍拦截</Text></Row>
  </Column>
}
`
	problems, warnings := guardUISource("ui/Pet.tsx", file)
	joined := strings.Join(problems, "\n")
	if strings.Contains(joined, "rounded") || strings.Contains(joined, "shadow") {
		t.Errorf("文件头豁免应放行圆角/阴影:\n%s", joined)
	}
	if !strings.Contains(joined, "onClick 无 role") {
		t.Errorf("豁免不覆盖 role 纪律:\n%s", joined)
	}
	if !strings.Contains(strings.Join(warnings, "\n"), "text-[11px]") {
		t.Errorf("豁免不覆盖字号提示:%v", warnings)
	}

	line := `import { Column } from "mygo/ui"
export default function Card() {
  return <Column>
    {/* ada-ui-exempt: 品牌徽章 */}
    <Column class="rounded-[10px]" />
    <Column class="rounded-[10px]" />
    // ada-ui-exempt:
    <Column class="rounded-[10px]" />
  </Column>
}
`
	problems, _ = guardUISource("ui/Card.tsx", line)
	if n := strings.Count(strings.Join(problems, "\n"), "rounded-[10px]"); n != 2 {
		t.Errorf("行级豁免只放行一行、无理由不生效,应剩 2 处,实际 %d:\n%s", n, strings.Join(problems, "\n"))
	}
}

// 动态拼接片段与展开 props:片段里的违规类名仍拦截,
// {...props} 可能带 role 不误报 onClick。
func TestGuardUIDynamicAndSpread(t *testing.T) {
	src := `import { Row, Text } from "mygo/ui"
export default function Card(props: any) {
  return <Row {...props} onClick={() => {}} class={() => "py-1" + (props.on ? " rounded-[9px]" : " rounded-md")}>
    <Text class="text-[12px]">x</Text>
  </Row>
}
`
	problems, _ := guardUISource("ui/Card.tsx", src)
	joined := strings.Join(problems, "\n")
	if !strings.Contains(joined, "rounded-[9px]") {
		t.Errorf("拼接片段里的任意圆角应拦截:\n%s", joined)
	}
	if strings.Contains(joined, "onClick 无 role") {
		t.Errorf("展开 props 不应误报 onClick:\n%s", joined)
	}
}
