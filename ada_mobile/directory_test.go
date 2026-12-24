package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// settleUI 让抽屉/对话框的进出动效跑完，再截图或点击内部控件。
func settleUI(tt *ui.Tester) {
	for i := 0; i < 8; i++ {
		tt.Advance(80 * time.Millisecond)
		tt.Frame()
	}
}

func TestBuildDirRowsAndProfiles(t *testing.T) {
	list := []botProfile{
		{ID: "b1", Name: "甲", Mode: "lan", Addr: "10.0.0.1:1", Group: "办公室"},
		{ID: "b2", Name: "乙", Mode: "lan", Addr: "10.0.0.2:1"},
		{ID: "b3", Name: "丙", Mode: "relay", RelayAddr: "relay.example:17900", Room: "外卖", Group: "外卖组"},
		{ID: "b4", Name: "丁", Mode: "lan", Addr: "10.0.0.4:1", Group: "办公室"},
	}
	rows := buildDirRows(list)
	var got []string
	for _, r := range rows {
		got = append(got, r.Kind+":"+r.Key+":"+r.Title)
	}
	want := []string{
		"section:section:teams:项目组",
		"group:group:办公室:办公室",
		"bot:bot:b1:",
		"bot:bot:b4:",
		"group:group:外卖组:外卖组",
		"bot:bot:b3:",
		"section:section:bots:客户端",
		"bot:bot:b2:",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("分组顺序不符:\n got=%v\nwant=%v", got, want)
	}

	// 清理：去空白、空名兜底、重复/缺失 id 重新分配、空列表回填默认客户端。
	norm := normalizeProfiles([]botProfile{
		{ID: "x", Name: "  甲  ", Group: " 组 ", Addr: "  1.2.3.4:17890 "},
		{ID: "x", Name: "", Mode: "relay"},
	})
	if len(norm) != 2 || norm[0].ID != "x" || norm[0].Name != "甲" || norm[0].Group != "组" || norm[0].Addr != "1.2.3.4:17890" {
		t.Fatalf("清理结果不符: %+v", norm)
	}
	if norm[1].ID == "" || norm[1].ID == "x" || norm[1].Name == "" || norm[1].Mode != modeNameRelay {
		t.Fatalf("重复 id 应重新分配、空名应兜底: %+v", norm[1])
	}
	if def := normalizeProfiles(nil); len(def) != 1 || def[0].ID != defaultBotID {
		t.Fatalf("空列表应回填默认客户端: %+v", def)
	}

	// 端点文案与完成性判断。
	relay := botProfile{Mode: modeNameRelay, RelayAddr: "relay:17900", Room: "办公室"}
	// 房间号默认打码，点按显示后才出原文。
	if profileEndpoint(relay, false) != "中继 · relay:17900 · 房间 ••••" ||
		profileEndpoint(relay, true) != "中继 · relay:17900 · 房间 办公室" || !profileComplete(relay) {
		t.Fatalf("中继资料不符: %q / %q complete=%v",
			profileEndpoint(relay, false), profileEndpoint(relay, true), profileComplete(relay))
	}
	if profileComplete(botProfile{Mode: modeNameRelay, RelayAddr: "relay:17900"}) {
		t.Fatal("缺房间号不应视为完整")
	}
	if profileEndpoint(botProfile{}, false) != "局域网 · 尚未配置" {
		t.Fatalf("空地址端点文案不符: %q", profileEndpoint(botProfile{}, false))
	}
}

// TestMobileDrawerShowsBotsAndGroups 覆盖抽屉展示项目组/客户端、切换客户端、
// 添加与删除客户端、校验与配置持久化。
func TestMobileDrawerShowsBotsAndGroups(t *testing.T) {
	bots := []botProfile{
		{ID: "default", Name: "办公室电脑", Mode: "lan", Addr: "192.168.1.10:17890", Group: "研发项目组"},
		{ID: "bot-2", Name: "测试机", Mode: "lan", Addr: "192.168.1.20:17890", Group: "研发项目组"},
		{ID: "bot-3", Name: "家里电脑", Mode: "lan", Addr: "192.168.1.30:17890"},
	}
	office := newFakeTransport(control.SessionInfo{ID: "s-office", Title: "办公室会话", UpdatedAt: time.Now()})
	lab := newFakeTransport(control.SessionInfo{ID: "s-lab", Title: "测试机会话", UpdatedAt: time.Now()})
	byAddr := map[string]*fakeTransport{
		"192.168.1.10:17890": office,
		"192.168.1.20:17890": lab,
	}
	a := newApp()
	a.configFile = filepath.Join(t.TempDir(), "mobile.json")
	a.bots.Set(bots)
	a.activeBot.Set("default")
	a.applyProfile(bots[0])
	var dialed []connectConfig
	a.factory = func(cfg connectConfig, onUpdate func(control.Update)) (transport, control.HelloReply, error) {
		dialed = append(dialed, cfg)
		fake := byAddr[cfg.Addr]
		if fake == nil {
			return nil, control.HelloReply{}, fmt.Errorf("未知地址 %s", cfg.Addr)
		}
		fake.mu.Lock()
		fake.onUpdate = onUpdate
		fake.mu.Unlock()
		return fake, testHello(), nil
	}

	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	// 打开抽屉：按项目组展示客户端，未分组客户端放在「客户端」一节。
	if err := tt.Click("客户端与项目组"); err != nil {
		t.Fatalf("打开抽屉失败: %v", err)
	}
	for _, want := range []string{"客户端与项目组", "项目组", "研发项目组", "办公室电脑", "测试机", "客户端", "家里电脑", "当前", "添加客户端"} {
		waitTextUI(t, tt, want)
	}
	waitTextUI(t, tt, "局域网 · 192.168.1.10:17890")
	settleUI(tt)
	shotUI(t, tt, "mobile-drawer.png")

	// 点击「测试机」切换客户端：抽屉关闭，连接目标切成测试机地址并刷新会话。
	if err := tt.Click("切换到客户端 测试机"); err != nil {
		t.Fatalf("切换客户端失败: %v", err)
	}
	waitUntil(t, tt, "切到测试机并连接", func() bool {
		return tt.HasText("测试机会话") && !tt.HasText("添加客户端")
	})
	if a.activeBot.Peek() != "bot-2" || a.addr.Peek() != "192.168.1.20:17890" {
		t.Fatalf("当前客户端/地址不符: active=%q addr=%q", a.activeBot.Peek(), a.addr.Peek())
	}
	if len(dialed) != 1 || dialed[0].Addr != "192.168.1.20:17890" {
		t.Fatalf("应拨号测试机地址 1 次，实际 %+v", dialed)
	}
	waitTextUI(t, tt, "局域网 · 192.168.1.20:17890")

	// 再开抽屉添加客户端：空名称先校验，再填名称/地址/新项目组。
	if err := tt.Click("客户端与项目组"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "添加客户端")
	settleUI(tt)
	if err := tt.Click("添加客户端"); err != nil {
		t.Fatalf("打开添加客户端失败: %v", err)
	}
	waitTextUI(t, tt, "客户端设置")
	settleUI(tt)
	if err := tt.Click("保存客户端"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "请填写客户端名称")

	focusField(t, tt, "客户端名称")
	tt.Type("书房电脑")
	focusField(t, tt, "客户端地址")
	tt.Type("192.168.1.40:17890")
	focusField(t, tt, "所属项目组")
	tt.Type("新项目组")
	settleUI(tt)
	shotUI(t, tt, "mobile-drawer-editor.png")
	if err := tt.Click("保存客户端"); err != nil {
		t.Fatalf("保存客户端失败: %v", err)
	}
	waitUntil(t, tt, "新客户端出现在抽屉", func() bool {
		return tt.HasText("书房电脑") && tt.HasText("新项目组") && !tt.HasText("保存客户端")
	})
	waitTextUI(t, tt, "局域网 · 192.168.1.40:17890")
	settleUI(tt)
	shotUI(t, tt, "mobile-drawer-groups.png")

	// 持久化：客户端与项目组写进 mobile.json，重载后保持。
	raw, err := os.ReadFile(a.configFile)
	if err != nil {
		t.Fatal(err)
	}
	var cfg mobileConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("配置 JSON 非法: %v", err)
	}
	if len(cfg.Bots) != 4 || cfg.ActiveBot != "bot-2" {
		t.Fatalf("配置应保存 4 个客户端且当前为测试机: %+v", cfg)
	}
	foundStudy := false
	for _, b := range cfg.Bots {
		if b.Name == "书房电脑" && b.Group == "新项目组" && b.Addr == "192.168.1.40:17890" {
			foundStudy = true
		}
	}
	if !foundStudy {
		t.Fatalf("配置缺少书房电脑: %+v", cfg.Bots)
	}
	a2 := newApp()
	a2.configFile = a.configFile
	if !a2.loadConfig() {
		t.Fatal("应能加载客户端目录配置")
	}
	if a2.activeBot.Peek() != "bot-2" || a2.addr.Peek() != "192.168.1.20:17890" || len(a2.bots.Peek()) != 4 {
		t.Fatalf("重载不符: active=%q addr=%q bots=%d", a2.activeBot.Peek(), a2.addr.Peek(), len(a2.bots.Peek()))
	}

	// 删除刚添加的客户端：表单底部内联危险区里「保留」不删除，再次删除确认后才移除并持久化。
	if err := tt.Click("编辑客户端 书房电脑"); err != nil {
		t.Fatalf("打开编辑客户端失败: %v", err)
	}
	waitTextUI(t, tt, "删除客户端")
	settleUI(tt)
	if err := tt.Click("删除客户端"); err != nil {
		t.Fatalf("打开删除确认失败: %v", err)
	}
	waitTextUI(t, tt, "删除这个客户端？")
	settleUI(tt)
	shotUI(t, tt, "mobile-delete-confirm.png")
	if err := tt.Click("保留客户端"); err != nil {
		t.Fatalf("保留客户端失败: %v", err)
	}
	waitUntil(t, tt, "取消删除后危险区收起", func() bool { return !tt.HasText("删除这个客户端？") })
	// 表单在抽屉内原地切换，列表不在界面树里；以编辑器仍开着且表单值未丢为准。
	if !a.botEditorOpen.Peek() || a.botName.Peek() != "书房电脑" || a.overlayDepth() != 1 {
		t.Fatal("取消删除后应保留编辑器与客户端，且只有一个覆盖层")
	}
	if err := tt.Click("删除客户端"); err != nil {
		t.Fatalf("再次打开删除确认失败: %v", err)
	}
	waitTextUI(t, tt, "确认删除")
	settleUI(tt)
	if err := tt.Click("确认删除"); err != nil {
		t.Fatalf("确认删除失败: %v", err)
	}
	waitUntil(t, tt, "书房电脑从抽屉移除", func() bool {
		return !tt.HasText("书房电脑") && !tt.HasText("新项目组")
	})
	raw, err = os.ReadFile(a.configFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "书房电脑") {
		t.Fatalf("配置里不应残留已删除的客户端: %s", raw)
	}
}

// TestBotEditorRelayAndSingleBotGuard 覆盖中继型客户端的校验与「至少保留一个」保护。
func TestBotEditorRelayAndSingleBotGuard(t *testing.T) {
	fake := newFakeTransport()
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("客户端与项目组"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("添加客户端"); err != nil {
		t.Fatal(err)
	}
	focusField(t, tt, "客户端名称")
	tt.Type("中继客户端")
	if err := tt.Click("中继配对"); err != nil {
		t.Fatalf("切换中继配对失败: %v", err)
	}
	waitTextUI(t, tt, "客户端中继地址")
	if err := tt.Click("保存客户端"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "请填写中继地址")
	focusField(t, tt, "客户端中继地址")
	tt.Type("relay.example.com:17900")
	if err := tt.Click("保存客户端"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "请填写房间号")
	focusField(t, tt, "客户端房间号")
	tt.Type("研发-测试")
	if err := tt.Click("保存客户端"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "中继客户端出现在抽屉", func() bool {
		return tt.HasText("中继客户端") && !tt.HasText("保存客户端")
	})
	waitTextUI(t, tt, "中继 · relay.example.com:17900 · 房间 ••••")

	// 编辑唯一/当前客户端：只剩一个时不允许删除。
	// 这里先保底验证删除最后一个客户端会被拦住。
	a.bots.Set([]botProfile{{ID: "only", Name: "唯一客户端", Mode: modeNameLAN, Addr: "127.0.0.1:17890"}})
	a.activeBot.Set("only")
	a.applyProfile(a.bots.Peek()[0])
	a.openBotEditor("only", "")
	tt.Frame()
	waitUntil(t, tt, "只剩一个时的提示", func() bool { return tt.HasText("至少保留一个客户端，无法删除") })
}
