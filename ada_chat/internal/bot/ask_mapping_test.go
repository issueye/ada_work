package bot

// ask.request 的参数映射:多选、无选项、空题干与缺 id 的处理,以及超时换算。

import (
	"encoding/json"

	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
	"testing"
	"time"
)

func TestRPCAskItemsMapping(t *testing.T) {
	raw := `{"sessionId":"s1","timeoutSeconds":60,"questions":[
		{"id":"q1","question":"要开哪些检查?","multiple":true,
		 "options":[{"id":"a","label":"A"},{"id":"b","label":"B","description":"B 的说明"}]},
		{"question":"补充?","multiple":true},
		{"id":"q3","question":"   "},
		{"question":"单选","options":[{"id":"c","label":"C"},{"id":"","label":"缺 id"}]}
	]}`
	var p client.AskParams
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("解析 ask.request 失败: %v", err)
	}
	items := rpcAskItems(p)
	if len(items) != 3 {
		t.Fatalf("空题干应跳过,得到 %d 题: %+v", len(items), items)
	}
	// 有选项的多选:透传,描述保留。
	if !items[0].Multiple || len(items[0].Options) != 2 || items[0].Options[1].Description != "B 的说明" {
		t.Fatalf("多选映射不对: %+v", items[0])
	}
	// 没有选项的多选:改成自由输入,不画勾选框。
	if items[1].Multiple || !items[1].AllowFreeText || len(items[1].Options) != 0 {
		t.Fatalf("无选项的多选应转自由输入: %+v", items[1])
	}
	if items[1].ID != "q2" {
		t.Fatalf("缺 id 应补题号: %q", items[1].ID)
	}
	// 第 4 题在原始顺序里是第 4 个,补成 q4;空 id 的选项被丢掉,不影响 Multiple。
	if items[2].ID != "q4" || len(items[2].Options) != 1 || items[2].Options[0].ID != "c" {
		t.Fatalf("单选映射不对: %+v", items[2])
	}
	if items[2].Multiple {
		t.Fatalf("单选不该被标成多选: %+v", items[2])
	}
}

// TestRPCAskTimeout 超时要和 agent 侧对齐:工具给的时长经 seam 的 Duration
// 序列化成纳秒下发,桌面不能只认老的 timeoutSeconds(否则永远等 5 分钟)。
func TestRPCAskTimeout(t *testing.T) {
	raw := `{"sessionId":"s1","timeout":60000000000,"questions":[{"question":"q"}]}`
	var p client.AskParams
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("解析 ask.request 失败: %v", err)
	}
	if got := p.TimeoutDuration(); got != time.Minute {
		t.Fatalf("纳秒形式的超时没有换算成 1 分钟: %v", got)
	}
	// 老形状(秒)优先;没有超时按 5 分钟;超过 15 分钟截到 15 分钟。
	p.TimeoutSeconds = 30
	if got := p.TimeoutDuration(); got != 30*time.Second {
		t.Fatalf("秒形式应优先: %v", got)
	}
	p.TimeoutSeconds = 0
	p.Timeout = 0
	if got := p.TimeoutDuration(); got != 5*time.Minute {
		t.Fatalf("没有超时应按 5 分钟: %v", got)
	}
	p.Timeout = int64(time.Hour)
	if got := p.TimeoutDuration(); got != 15*time.Minute {
		t.Fatalf("超时上限应为 15 分钟: %v", got)
	}
}
