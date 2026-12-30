package plugins

import "testing"

// 多 message.renderer 插件顺序稳定:order 优先,其次插件 id。
func TestSortMessageInstsStable(t *testing.T) {
	insts := []messageInst{
		{pluginID: "beta", component: "B", order: 10},
		{pluginID: "alpha", component: "A", order: 10},
		{pluginID: "gamma", component: "G", order: 1},
	}
	sortMessageInsts(insts)
	want := []string{"gamma", "alpha", "beta"}
	for i, id := range want {
		if insts[i].pluginID != id {
			t.Fatalf("顺序[%d]=%s want %s", i, insts[i].pluginID, id)
		}
	}
	if messageRendererMaxHeight != 160 {
		t.Fatalf("高度预算应与 check/文档一致 160,得到 %d", messageRendererMaxHeight)
	}
}
