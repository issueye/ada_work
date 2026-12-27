package control

import (
	"strings"
	"testing"
)

// 批 4 单源词表门禁:全集无重复、形状合法;桌面/bridge/移动/TS
// 生成类型都从这里取,词表本身先不能自相矛盾。
func TestVocabWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, name := range BotEnvNames() {
		if !strings.HasPrefix(name, "ADA_BOT_") || seen[name] {
			t.Fatalf("身份环境变量非法或重复: %q", name)
		}
		seen[name] = true
	}
	if len(seen) != 7 {
		t.Fatalf("身份环境变量应为 7 个,得到 %d", len(seen))
	}
	seen = map[string]bool{}
	for _, m := range ReverseMethods() {
		if m == "" || seen[m] || !IsReverseMethod(m) {
			t.Fatalf("反向方法非法或重复: %q", m)
		}
		seen[m] = true
	}
	for _, p := range ReverseMethodPrefixes() {
		if !strings.HasSuffix(p, ".") || !IsReverseMethod(p+"probe") {
			t.Fatalf("动态方法族前缀非法: %q", p)
		}
	}
	if IsReverseMethod("bot.nope") || IsReverseMethod("") {
		t.Fatal("词表外方法不应命中")
	}
}

func TestNormalizeExecModeVocab(t *testing.T) {
	cases := map[string]string{
		ExecModeRobot: ExecModeRobot, ExecModeLegacyQuiet: ExecModeRobot,
		ExecModeAgent: ExecModeAgent, ExecModeLegacyDetail: ExecModeAgent,
		"": "", "bogus": "",
	}
	for in, want := range cases {
		if got := NormalizeExecMode(in); got != want {
			t.Errorf("NormalizeExecMode(%q)=%q, want %q", in, got, want)
		}
	}
}
