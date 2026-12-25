package bus

// 对外 API 文档覆盖率门禁(批 H5):bus 限额的关键数值必须出现在
// 技能 fullstack.md 限额表。期望字符串由 DefaultLimits() 的数值
// 现算:改限额不改文档,这里就红并指出哪项对不上。UI poll 的
// 4000 rune 截断在 app 层,门禁在 internal/app。

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestBusLimitsDocumented(t *testing.T) {
	const ref = "../../../ada_go/plugins/tool/plugin-helper/skills/plugin-authoring/references/fullstack.md"
	raw, err := os.ReadFile(ref)
	if err != nil {
		t.Fatalf("读文档 %s 失败: %v(文档被移动时同步改本门禁的路径)", ref, err)
	}
	doc := string(raw)
	l := DefaultLimits()
	want := []struct{ label, text string }{
		{"正文上限", fmt.Sprintf("%dK rune", l.MaxTextRunes/1024)},
		{"attrs 个数", fmt.Sprintf("≤%d 个", l.MaxAttrs)},
		{"attrs key 长", fmt.Sprintf("key ≤%d", l.MaxAttrKey)},
		{"attrs value 长", fmt.Sprintf("value ≤%d", l.MaxAttrValue)},
		{"attrs 总量", fmt.Sprintf("总 ≤%dKiB", l.MaxAttrsBytes/1024)},
		{"主题总长", fmt.Sprintf("≤%d 字符", l.MaxTopicLen)},
		{"主题层数", fmt.Sprintf("≤%d 层", l.MaxTopicDepth)},
		{"主题段长", fmt.Sprintf("段 ≤%d", l.MaxSegmentLen)},
		{"每插件订阅数", fmt.Sprintf("每插件 ≤%d 条", l.MaxSubsPerPlugin)},
		{"订阅总数", fmt.Sprintf("合计 ≤%d", l.MaxSubsTotal)},
		{"队列条数", fmt.Sprintf("≤%d 条 / %dMiB", l.MaxQueueMessages, l.MaxQueueBytes>>20)},
		{"消息 TTL", fmt.Sprintf("TTL %d 分钟", int(l.MessageTTL.Minutes()))},
		{"发布速率", fmt.Sprintf("%d 次/分钟", l.PublishPerMin)},
		{"扇出上限", fmt.Sprintf("扇出 ≤%d", l.MaxFanout)},
	}
	for _, w := range want {
		if !strings.Contains(doc, w.text) {
			t.Errorf("bus 限额「%s」现值应在技能 fullstack.md 写成 %q,但文档里没有,请更新 %s §1 限额表", w.label, w.text, ref)
		}
	}
}
