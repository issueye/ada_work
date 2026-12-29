package validation

import (
	"strings"
	"testing"
)

// TestDiscoveryTemplatesStrictlyClassified 止漂移:发现能
// 发出的每条模板(根形态与 cd 子模块形态)必须被本包严格
// 分类认作验证——completion-audit 据此记验证覆盖,发现
// 发了分类不认的命令等于让模型白跑。宿主判定侧另有等价
// 测试(ada_chat)对同一 Templates 清单对账。
func TestDiscoveryTemplatesStrictlyClassified(t *testing.T) {
	for _, tpl := range Templates {
		for _, cmd := range []string{tpl, Command{Command: tpl, Dir: "ada_chat"}.Line()} {
			if !IsStrictCmd(cmd) {
				t.Errorf("发现模板不被严格分类认作验证: %s", cmd)
			}
			if _, ok := StrictScopes(cmd, ""); !ok {
				t.Errorf("发现模板无严格覆盖作用域: %s", cmd)
			}
		}
	}
}

// TestCommandLineQuoting:子目录恒双引号引用,- 开头加 ./
// 前缀防 cd 选项注入;根模块原样。
func TestCommandLineQuoting(t *testing.T) {
	cases := map[Command]string{
		{Command: "go test ./..."}:                "go test ./...",
		{Command: "go test ./...", Dir: "."}:      "go test ./...",
		{Command: "go test ./...", Dir: "ada_go"}: `cd "ada_go" && go test ./...`,
		{Command: "go test ./...", Dir: "-P"}:     `cd "./-P" && go test ./...`,
		{Command: "npm run test", Dir: "my web"}:  `cd "my web" && npm run test`,
		{Command: "npm run test", Dir: "a&b;c|d"}: `cd "a&b;c|d" && npm run test`,
	}
	for c, want := range cases {
		if got := c.Line(); got != want {
			t.Errorf("%+v Line=%q, want %q", c, got, want)
		}
	}
}

// TestSafeDirName:注入面目录名拒绝,正常名放行。
func TestSafeDirName(t *testing.T) {
	for _, name := range []string{"ada_go", "my web", "a&b", "-P", "模块", "模块一", "привет"} {
		if !SafeDirName(name) {
			t.Errorf("应放行: %q", name)
		}
	}
	for _, name := range []string{"", ".", "..", "a\nb", "a\rb", `a"b`, "a$b", "a`b", "a%b", "a!b", `a\b`, "a/b", "аda_chat", "a\u202eb", "ada\u200bchat", "αlpha"} {
		if SafeDirName(name) {
			t.Errorf("应拒绝: %q", name)
		}
	}
}

// TestGuideText:无命令明示无验证记录;多模块带 cd 与分
// 模块口径;漏发现说明拼进注意段。
func TestGuideText(t *testing.T) {
	if got := GuideText(Discovery{}); !strings.Contains(got, "无验证记录") {
		t.Fatalf("无命令应要求明示: %s", got)
	}
	got := GuideText(Discovery{
		Commands: []Command{
			{Command: "go test ./...", Dir: "ada_go"},
			{Command: "npm run test", Dir: "web"},
		},
		Notes: []string{NoteUnsafeDir(1)},
	})
	for _, want := range []string{`cd "ada_go" && go test ./...`, "各模块结局分别汇报", "observation", "注意:另有 1 个子目录名含不安全字符"} {
		if !strings.Contains(got, want) {
			t.Fatalf("GuideText 缺 %q: %s", want, got)
		}
	}
}
