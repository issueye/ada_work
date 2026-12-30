package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

func uiShot(t *testing.T, tt *hostui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ADA_CHAT_SHOT_DIR")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

// isolateStatePath 把 state 文件指到临时路径:家目录默认跟随 state.json 所在目录,
// 所以这一句同时也隔离了机器人的家目录。
func isolateStatePath(t *testing.T) {
	t.Helper()
	t.Cleanup(app.SetStatePath(filepath.Join(t.TempDir(), "state.json")))
}

// dialogFrame 等弹窗的入场动画播完再画一帧,和其它弹窗用例的节奏一致。
// 排队打开的弹窗(等上一个退场)在第一帧末尾才被放行,要再过一会儿、多画一帧才看得见。
func dialogFrame(tt *hostui.Tester) {
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
}

// restartCountingEngine 只数进程起了几次、停了几次。
type restartCountingEngine struct{ starts, stops int }

func (e *restartCountingEngine) Start(*app.Bot) error                    { e.starts++; return nil }
func (e *restartCountingEngine) Stop(int) error                          { e.stops++; return nil }
func (e *restartCountingEngine) Send(*app.Bot, int, string, int) error   { return nil }
func (e *restartCountingEngine) Cancel(int, int) error                   { return nil }
func (e *restartCountingEngine) Approve(int, string, bool, string) error { return nil }
func (e *restartCountingEngine) Close() error                            { return nil }
