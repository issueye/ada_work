package app

// 机器人层插件覆盖:三态读写、有效停用集折算、写盘失败回滚、随包。

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestBotPluginOverrideTriState 守住三态:跟随全局、显式开覆盖全局关、
// 显式关优先、回到跟随删记录;有效集随之折算。
func TestBotPluginOverrideTriState(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := &App{
		Prefs: Prefs{DisabledPlugins: []string{"global-off", "shared-off"}},
		Bots:  []*Bot{{ID: 1, Name: "甲"}, {ID: 2, Name: "乙"}},
	}
	bot := a.BotByID(1)

	// 缺席=跟随:有效集就是全局停用表。
	if got := a.BotPluginOverride(1, "global-off"); got != OverrideFollow {
		t.Fatalf("缺席应为跟随, got %v", got)
	}
	if got := a.EffectiveDisabledPluginIDs(bot); !slices.Equal(got, []string{"global-off", "shared-off"}) {
		t.Fatalf("跟随时有效集应等于全局表, got %v", got)
	}
	if a.EffectivePluginEnabled(bot, "global-off") || !a.EffectivePluginEnabled(bot, "other") {
		t.Fatal("跟随时有效状态应等于全局层")
	}

	// 显式开覆盖全局关;另一个机器人不受影响。
	if changed, err := a.SetBotPluginOverride(1, "global-off", OverrideOn); err != nil || !changed {
		t.Fatalf("设置显式开: changed=%v err=%v", changed, err)
	}
	if got := a.EffectiveDisabledPluginIDs(bot); !slices.Equal(got, []string{"shared-off"}) {
		t.Fatalf("显式开应从有效集摘掉, got %v", got)
	}
	if !a.EffectivePluginEnabled(bot, "global-off") {
		t.Fatal("显式开后有效状态应为开")
	}
	if a.EffectivePluginEnabled(a.BotByID(2), "global-off") {
		t.Fatal("覆盖只对本机器人生效")
	}

	// 显式关优先于全局开。
	if _, err := a.SetBotPluginOverride(1, "extra", OverrideOff); err != nil {
		t.Fatal(err)
	}
	if got := a.EffectiveDisabledPluginIDs(bot); !slices.Equal(got, []string{"extra", "shared-off"}) {
		t.Fatalf("显式关应进有效集, got %v", got)
	}

	// 幂等:重复设置同值不写盘、不报变化。
	if changed, err := a.SetBotPluginOverride(1, "extra", OverrideOff); err != nil || changed {
		t.Fatalf("幂等设置: changed=%v err=%v", changed, err)
	}

	// 回到跟随:记录删除,有效状态回到全局层。
	if _, err := a.SetBotPluginOverride(1, "global-off", OverrideFollow); err != nil {
		t.Fatal(err)
	}
	if _, ok := bot.PluginOverrides["global-off"]; ok {
		t.Fatal("跟随不应留记录")
	}
	if a.EffectivePluginEnabled(bot, "global-off") {
		t.Fatal("回到跟随后应随全局关")
	}

	// 落盘:重读 state.json 后覆盖表一致。
	a2 := &App{}
	a2.restore()
	if got := a2.BotPluginOverride(1, "extra"); got != OverrideOff {
		t.Fatalf("重读后覆盖应保留, got %v", got)
	}
}

// TestBotPluginOverrideRollbackOnSaveFailure:写盘失败回滚内存,不留半截状态。
func TestBotPluginOverrideRollbackOnSaveFailure(t *testing.T) {
	// state 路径的父目录被一个普通文件占住,MkdirAll 必失败。
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	withStatePath(t, filepath.Join(blocker, "state.json"))
	a := &App{Bots: []*Bot{{ID: 1, Name: "甲", PluginOverrides: map[string]bool{"keep": false}}}}
	changed, err := a.SetBotPluginOverride(1, "new-one", OverrideOff)
	if err == nil || !changed {
		t.Fatalf("写盘失败应报错: changed=%v err=%v", changed, err)
	}
	if got := a.BotPluginOverride(1, "new-one"); got != OverrideFollow {
		t.Fatalf("失败应回滚, got %v", got)
	}
	if got := a.BotPluginOverride(1, "keep"); got != OverrideOff {
		t.Fatalf("既有覆盖不应被回滚误伤, got %v", got)
	}
}

// TestBotBundleCarriesPluginOverrides:覆盖表随 .adabot 导出导入;
// 没有覆盖表的旧包照常导入(字段缺席=跟随)。
func TestBotBundleCarriesPluginOverrides(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	a := &App{Engine: &queueEngine{}}
	bot, err := a.AddBot(Bot{
		Name: "甲", Workspace: t.TempDir(),
		PluginOverrides: map[string]bool{"on-one": true, "off-one": false},
	})
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "甲.adabot")
	man, err := a.ExportBot(bot.ID, dst)
	if err != nil {
		t.Fatal(err)
	}
	if len(man.Bot.PluginOverrides) != 2 || !man.Bot.PluginOverrides["on-one"] || man.Bot.PluginOverrides["off-one"] {
		t.Fatalf("清单应带覆盖表: %+v", man.Bot.PluginOverrides)
	}
	imported, err := a.ImportBot(dst)
	if err != nil {
		t.Fatal(err)
	}
	if a.BotPluginOverride(imported.ID, "on-one") != OverrideOn ||
		a.BotPluginOverride(imported.ID, "off-one") != OverrideOff ||
		a.BotPluginOverride(imported.ID, "absent") != OverrideFollow {
		t.Fatalf("导入后覆盖表不对: %+v", imported.PluginOverrides)
	}

	// 旧包(清单无 pluginOverrides)导入不报错,覆盖为空。
	legacy := filepath.Join(t.TempDir(), "legacy.adabot")
	writeRawBundle(t, legacy, bundleManifest("乙"), nil)
	old, err := a.ImportBot(legacy)
	if err != nil {
		t.Fatalf("旧包应可导入: %v", err)
	}
	if len(old.PluginOverrides) != 0 {
		t.Fatalf("旧包覆盖应为空: %+v", old.PluginOverrides)
	}
}
