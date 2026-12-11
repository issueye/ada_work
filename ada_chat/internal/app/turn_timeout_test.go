package app

// 一轮回答的时长策略:「多久没有新进展」才是判死条件,总时长只是最后一道闸。

import (
	"testing"
	"time"
)

// TestTurnIdleTimeout 守住默认与设置:默认 10 分钟;设置里填了分钟数就用它;
// 0 回到默认。总时长上限 60 分钟。
func TestTurnIdleTimeout(t *testing.T) {
	a := &App{}
	if got := a.TurnIdleTimeout(); got != 10*time.Minute {
		t.Fatalf("默认应为 10 分钟,得到 %v", got)
	}
	a.Prefs.TurnIdleMinutes = 25
	if got := a.TurnIdleTimeout(); got != 25*time.Minute {
		t.Fatalf("设置应生效,得到 %v", got)
	}
	a.Prefs.TurnIdleMinutes = 0
	if got := a.TurnIdleTimeout(); got != 10*time.Minute {
		t.Fatalf("0 应回到默认,得到 %v", got)
	}
	if got := a.TurnMaxTimeout(); got != 60*time.Minute {
		t.Fatalf("单轮总时长上限应为 60 分钟,得到 %v", got)
	}
}
