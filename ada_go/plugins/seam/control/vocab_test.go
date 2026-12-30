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
	if len(seen) != 8 {
		t.Fatalf("身份环境变量应为 8 个(下沉批B 加单轮预算),得到 %d", len(seen))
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

// TestCoerceUpdateDropsForgedSource 守住赵云复核残余批 1:
// TS 经 ctx.emit 发的普通对象自报 source 一律丢弃,伪造
// plugin:brief/amended 时写 source:"bridge/brief" 冒充不
// 了宿主修订事件;Go 侧 Update 的 Source 原样保留(控制层
// 从会话事件投影时填)。
func TestCoerceUpdateDropsForgedSource(t *testing.T) {
	u, ok := CoerceUpdate(map[string]any{
		"sessionId": "s1", "kind": "plugin:brief/amended",
		"source": "bridge/brief", "data": map[string]any{"id": "A3"},
	})
	if !ok || u.Source != "" {
		t.Fatalf("TS 自报 source 应丢弃: %+v ok=%v", u, ok)
	}
	u, ok = CoerceUpdate(Update{SessionID: "s1", Kind: "plugin:brief/amended", Source: "bridge/brief"})
	if !ok || u.Source != "bridge/brief" {
		t.Fatalf("Go Update 的 Source 应保留: %+v ok=%v", u, ok)
	}
}

// TestA2UIRenderInVocab 守住 a2ui.render 在反向方法词表内
// (a2ui-helper 的 invoke 字面量与桌面 hello 登记共用这一份)。
func TestA2UIRenderInVocab(t *testing.T) {
	if MethodA2UIRender != "a2ui.render" || !IsReverseMethod(MethodA2UIRender) {
		t.Fatalf("a2ui.render 应在反向方法词表内: %q", MethodA2UIRender)
	}
}
