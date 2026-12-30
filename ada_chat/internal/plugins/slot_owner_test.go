package plugins

// page.main / drawer.right 的所有权语义。
//
// 这两处是「谁能占用宿主的一块区域」的仲裁,规则错了会让用户在无提示的情况下
// 被切走界面,所以单独测:占用、幂等、冲突拒绝、只有占用者能关、宿主能强制收回。

import (
	"path/filepath"
	"sync"
	"testing"

	"ada_chat/internal/app"
)

// ownerHost 造一个不做插件装载的宿主:只管仲裁逻辑。
func ownerHost(t *testing.T) *Host {
	t.Helper()
	app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	h, err := New(&app.App{}, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建宿主: %v", err)
	}
	t.Cleanup(h.Stop)
	// owner 校验只认真声明槽位的已装载插件:登记 alpha/beta
	// 的 page+drawer 视图(不跑组件,只占槽位表)。
	for _, id := range []string{"alpha", "beta"} {
		h.tsxPlugins[id] = &tsxPlugin{id: id, slots: []tsxSlot{
			{view: SlotView{ID: "slot:page.main:" + id + ":0", Slot: SlotPageMain, Plugin: id, Component: "Page"}},
			{view: SlotView{ID: "slot:drawer.right:" + id + ":1", Slot: SlotDrawerRight, Plugin: id, Component: "Drawer"}},
		}}
	}
	return h
}

// TestPageOwnerOpenAndClose 守住最基本的占用与释放。
func TestPageOwnerOpenAndClose(t *testing.T) {
	h := ownerHost(t)

	if got := h.PageOwner(); got != "" {
		t.Fatalf("初始应空闲,得到 %q", got)
	}
	h.onPluginEvent("alpha", EventPageOpen, nil)
	if got := h.PageOwner(); got != "alpha" {
		t.Fatalf("alpha 应占用整页,得到 %q", got)
	}
	// 重复 open 幂等:插件常在挂载时就请求一次,再来一次不该报错或抖动。
	h.onPluginEvent("alpha", EventPageOpen, nil)
	if got := h.PageOwner(); got != "alpha" {
		t.Fatalf("重复 open 应保持 alpha,得到 %q", got)
	}
	h.onPluginEvent("alpha", EventPageClose, nil)
	if got := h.PageOwner(); got != "" {
		t.Fatalf("close 后应空闲,得到 %q", got)
	}
}

// TestPageOwnerRejectsTakeover 守住「不抢占」:后到的插件被拒,当前占用者不变。
//
// 抢占会让用户正在看的页被无提示换掉,这是比"打不开"更糟的体验。
func TestPageOwnerRejectsTakeover(t *testing.T) {
	h := ownerHost(t)

	h.onPluginEvent("alpha", EventPageOpen, nil)
	h.onPluginEvent("beta", EventPageOpen, nil)
	if got := h.PageOwner(); got != "alpha" {
		t.Fatalf("beta 不该抢走 alpha 的整页,得到 %q", got)
	}
	// beta 也不能关掉 alpha 的页(只有占用者能关自己)。
	h.onPluginEvent("beta", EventPageClose, nil)
	if got := h.PageOwner(); got != "alpha" {
		t.Fatalf("beta 不该关掉 alpha 的页,得到 %q", got)
	}
}

// TestDrawerOwnerIndependent 守住两处槽位互不影响:开着整页也能开抽屉。
func TestDrawerOwnerIndependent(t *testing.T) {
	h := ownerHost(t)

	h.onPluginEvent("alpha", EventPageOpen, nil)
	h.onPluginEvent("beta", EventDrawerOpen, nil)

	if got := h.PageOwner(); got != "alpha" {
		t.Fatalf("整页应是 alpha,得到 %q", got)
	}
	if got := h.DrawerOwner(); got != "beta" {
		t.Fatalf("抽屉应是 beta(两处槽位独立),得到 %q", got)
	}

	// 关抽屉不影响整页。
	h.onPluginEvent("beta", EventDrawerClose, nil)
	if got := h.DrawerOwner(); got != "" {
		t.Fatalf("抽屉应已关闭,得到 %q", got)
	}
	if got := h.PageOwner(); got != "alpha" {
		t.Fatalf("关抽屉不该影响整页,得到 %q", got)
	}
}

// TestHostForceClose 守住宿主的强制收回:用户点返回栏/× 时不等插件同意。
func TestHostForceClose(t *testing.T) {
	h := ownerHost(t)

	h.onPluginEvent("alpha", EventPageOpen, nil)
	h.onPluginEvent("alpha", EventDrawerOpen, nil)

	h.ClosePage()
	if got := h.PageOwner(); got != "" {
		t.Fatalf("宿主应能强制收回整页,得到 %q", got)
	}
	h.CloseDrawer()
	if got := h.DrawerOwner(); got != "" {
		t.Fatalf("宿主应能强制收回抽屉,得到 %q", got)
	}

	// 强制收回后别的插件可以占:说明所有权真的被清掉了,不是只改了显示。
	h.onPluginEvent("beta", EventPageOpen, nil)
	if got := h.PageOwner(); got != "beta" {
		t.Fatalf("收回后 beta 应能占用,得到 %q", got)
	}
}

// TestCloseIdleIsNoop 守住「没有占用时关闭不报错」:
// 额返回栏/× 可能比插件状态晚一帧,不能因此 panic 或打错误日志。
func TestCloseIdleIsNoop(t *testing.T) {
	h := ownerHost(t)
	h.ClosePage()
	h.CloseDrawer()
	if h.PageOwner() != "" || h.DrawerOwner() != "" {
		t.Fatal("空闲时关闭应保持空闲")
	}
}

// TestOwnerNoRace 用并发读写验证 atomic 用法:UI 线程每帧读,
// 插件线程随时写,不能靠一把 mu 互斥。
func TestOwnerNoRace(t *testing.T) {
	h := ownerHost(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				h.onPluginEvent("alpha", EventPageOpen, nil)
				h.onPluginEvent("alpha", EventPageClose, nil)
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_ = h.PageOwner()
				_ = h.DrawerOwner()
			}
		}()
	}
	wg.Wait()
}

// 未声明槽位/未装载者发 page.open 不得成为 owner(空白页/占用残留)。
func TestOwnerRejectsUndeclared(t *testing.T) {
	h := ownerHost(t)
	h.onPluginEvent("ghost", EventPageOpen, nil)
	if got := h.PageOwner(); got != "" {
		t.Fatalf("未装载者不应占用整页,得到 %q", got)
	}
	h.onPluginEvent("ghost", EventDrawerOpen, nil)
	if got := h.DrawerOwner(); got != "" {
		t.Fatalf("未装载者不应打开抽屉,得到 %q", got)
	}
}

// drawer 绘制只认 drawerOwner:page 被 A 占、drawer 被 B 占时
// 抽屉只画 B;无人占抽屉时不画任何 drawer 视图(不堆叠)。
func TestDrawerDrawViewsFilterByDrawerOwner(t *testing.T) {
	h := ownerHost(t)
	if views := h.slotDrawViews(SlotDrawerRight); len(views) != 0 {
		t.Fatalf("无人占抽屉时不应画视图,得到 %d", len(views))
	}
	h.onPluginEvent("alpha", EventPageOpen, nil)
	h.onPluginEvent("beta", EventDrawerOpen, nil)
	views := h.slotDrawViews(SlotDrawerRight)
	if len(views) != 1 || views[0].Plugin != "beta" {
		t.Fatalf("抽屉应只画 beta,得到 %+v", views)
	}
	page := h.slotDrawViews(SlotPageMain)
	if len(page) != 1 || page[0].Plugin != "alpha" {
		t.Fatalf("整页应只画 alpha,得到 %+v", page)
	}
}

// owner 视图消失(单槽位停用/卸载竞态)时 Reconcile 收回残留,
// 别的插件随后能进入。
func TestReconcileSlotOwnersHealsStale(t *testing.T) {
	h := ownerHost(t)
	h.onPluginEvent("alpha", EventPageOpen, nil)
	h.onPluginEvent("alpha", EventDrawerOpen, nil)
	delete(h.tsxPlugins, "alpha")
	h.ReconcileSlotOwners()
	if h.PageOwner() != "" || h.DrawerOwner() != "" {
		t.Fatalf("残留 owner 应被收回,page=%q drawer=%q", h.PageOwner(), h.DrawerOwner())
	}
	h.onPluginEvent("beta", EventPageOpen, nil)
	if got := h.PageOwner(); got != "beta" {
		t.Fatalf("收回后 beta 应能占用,得到 %q", got)
	}
}
