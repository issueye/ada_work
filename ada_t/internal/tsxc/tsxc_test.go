package tsxc

import (
	"strings"
	"testing"
)

func TestExtractSkipsLookalikesAndReadsMetadata(t *testing.T) {
	src := "/* export const template = <Fake /> */\n" +
		"const re = /export const template = <Fake=>/\n" +
		"const tpl = `export const template = ${re.source}`\n" +
		"const marker = 'export const style = \"fake\"'\n" +
		"export default {\n" +
		"  name: 'Real',\n" +
		"  components: { name: 'NestedMustNotWin' },\n" +
		"  setup() { const inner = { name: 'AlsoNested' }; return { inner } },\n" +
		"}\n" +
		"export const template = (\n" +
		"  /* 根外 JS 注释 */\n" +
		"  <Column><Text>ok</Text></Column>\n" +
		")\n" +
		"export const style = \".x { color: #abc; }\";\n" +
		"export const i18n = { \"zh-CN\": { \"k\": \"文案\" } }\n"
	ex, err := Extract(src)
	if err != nil {
		t.Fatalf("提取失败: %v", err)
	}
	if ex.Name != "Real" || len(ex.Template) != 5 || ex.Template[0].Name != "Column" {
		t.Fatalf("name=%q tokens=%+v", ex.Name, ex.Template)
	}
	if !ex.HasStyle || ex.Style != ".x { color: #abc; }" || ex.StyleLine != 14 {
		t.Fatalf("style=%q line=%d", ex.Style, ex.StyleLine)
	}
	if !ex.HasI18n || !strings.Contains(ex.I18n, `"k": "文案"`) {
		t.Fatalf("i18n=%q", ex.I18n)
	}
	if !ex.HasCode() {
		t.Fatal("setup 脚本应被保留")
	}
	script := string(ex.Script)
	for _, kept := range []string{"export default", "name: 'Real'", "export const template = <Fake=>"} {
		if !strings.Contains(script, kept) {
			t.Errorf("脚本丢失 %q:\n%s", kept, script)
		}
	}
	if tail := script[strings.LastIndex(script, "}\n")+2:]; strings.TrimSpace(tail) != "" {
		t.Fatalf("default export 之后的真实外观声明应被剥离:\n%s", script)
	}
	// 等长剥离：字节数不变、行数不变，诊断坐标不需要换算。
	if len(ex.Script) != len(src) || strings.Count(string(ex.Script), "\n") != strings.Count(src, "\n") {
		t.Fatalf("剥离应保持长度与行数: src=%d/%d script=%d/%d", len(src), strings.Count(src, "\n"), len(ex.Script), strings.Count(string(ex.Script), "\n"))
	}
}

func TestExtractPureAndEscapedStyle(t *testing.T) {
	src := "// 纯外观组件\n" +
		"export const template = (<Column />)\n" +
		"export const style = '.x { font-size: 12; }'\n" +
		"export const i18n = { \"en\": { \"hi\": \"hi\" } }\n"
	ex, err := Extract(src)
	if err != nil {
		t.Fatal(err)
	}
	if ex.Name != "" || ex.HasCode() {
		t.Fatalf("纯外观组件 name=%q hasCode=%v", ex.Name, ex.HasCode())
	}
	if ex.Style != ".x { font-size: 12; }" || ex.StyleLine != 3 {
		t.Fatalf("style=%q line=%d", ex.Style, ex.StyleLine)
	}

	// 模板字符串 cooked 转义与末尾分号。
	esc := "export const template = (<Column />)\n" +
		"export const style = `\n.x { color: #abc; }\\n.y { color: #def; }\n`;\n"
	ex2, err := Extract(esc)
	if err != nil {
		t.Fatal(err)
	}
	if ex2.Style != "\n.x { color: #abc; }\n.y { color: #def; }\n" {
		t.Fatalf("模板字符串转义=%q", ex2.Style)
	}
	afterSemi := ex2.Script[len(ex2.Script)-3:]
	if strings.TrimSpace(string(afterSemi)) != "" {
		t.Fatalf("声明后的分号应被剥离: %q", afterSemi)
	}
}

func TestExtractErrors(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []string
	}{
		{"missing", "export default { name: 'X' }\n", []string{"EUISTRUCT 1:1", "export const template"}},
		{"annotation", "export const template: any = (<Column/>)\n", []string{"EUITEMPLATE 1:", "类型注解"}},
		{"duplicate_style", "export const template = (<Column/>)\nexport const style = \".x { font-size: 12; }\"\nexport const style = \".y { font-size: 12; }\"\n", []string{"EUISTRUCT 3:", "重复的 export const style"}},
		{"duplicate_i18n", "export const template = (<Column/>)\nexport const i18n = {}\nexport const i18n = {}\n", []string{"EUISTRUCT 3:", "重复的 export const i18n"}},
		{"i18n_not_object", "export const template = (<Column/>)\nexport const i18n = []\n", []string{"EUITEMPLATE 2:", "JSON 对象"}},
		{"unclosed_style", "export const template = (<Column/>)\nexport const style = `abc\n", []string{"EUITEMPLATE 2:", "没有闭合"}},
		{"style_interp", "export const template = (<Column/>)\nexport const style = `abc ${x}`\n", []string{"EUITEMPLATE 2:", "${} 插值"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Extract(tc.src)
			if err == nil {
				t.Fatal("应当报错")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Fatalf("缺少 %q: %v", w, err)
				}
			}
		})
	}
}

func TestExtractTemplateCommentsAndWhitespace(t *testing.T) {
	src := "export const template = (\n" +
		"  /* an ordinary JS comment before the only root */\n" +
		"  <Column>\n" +
		"    {/* JSX comment with <fake> and { braces } */}\n" +
		"    <Text>  前后空格保留 {name} 结束  </Text>\n" +
		"    <Text>\n" +
		"      第一行\n" +
		"      第二行\n" +
		"    </Text>\n" +
		"  </Column>\n" +
		")\n"
	ex, err := Extract(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(ex.Template) == 0 || ex.Template[0].Kind != "start" || ex.Template[0].Name != "Column" {
		t.Fatalf("root token 异常: %+v", ex.Template)
	}
	// 收集每个 Text 的 parts，验证注释被忽略、词间空白保留、多行折叠。
	type seg struct {
		kind string
		val  string
	}
	var got []seg
	var cur []string
	for _, tok := range ex.Template {
		if tok.Kind == "start" && tok.Name == "Text" {
			cur = nil
		}
		if tok.Kind == "text" {
			for _, p := range tok.Parts {
				if p.V != "" {
					cur = append(cur, "V:"+p.V)
				} else if p.E != nil {
					cur = append(cur, "E")
				}
			}
		}
		if tok.Kind == "end" && tok.Name == "Text" {
			got = append(got, seg{kind: "Text", val: strings.Join(cur, "|")})
		}
	}
	if len(got) != 2 || got[0].val != "V:  前后空格保留 |E|V: 结束  " || got[1].val != "V:第一行 第二行" {
		t.Fatalf("JSX 文本清理异常: %+v", got)
	}
}
