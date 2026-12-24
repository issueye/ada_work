package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

func testImageBase64(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 40, 28))
	for y := 0; y < 28; y++ {
		for x := 0; x < 40; x++ {
			img.Set(x, y, color.RGBA{R: uint8(60 + x*4), G: uint8(90 + y*5), B: 205, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func connectAndOpen(t *testing.T, tt *ui.Tester, title string) {
	t.Helper()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	waitTextUI(t, tt, "已连接")
	waitTextUI(t, tt, title)
	if err := tt.Click("打开会话 " + title); err != nil {
		t.Fatalf("打开会话失败: %v", err)
	}
	waitTextUI(t, tt, "开始对话")
}

// TestMobileRichAssistantMessage 覆盖富助手消息：思考折叠卡、工具卡（参数/结果/图片）、
// 计划卡、用量行、过程注记、复制与图片预览。
func TestMobileRichAssistantMessage(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "富消息", UpdatedAt: time.Now()})
	imgB64 := testImageBase64(t)
	fake.promptFn = func(_ context.Context, sessionID, _ string) (control.TurnResult, error) {
		push := func(kind string, data any) {
			raw, _ := json.Marshal(data)
			fake.pushUpdate(control.Update{SessionID: sessionID, Kind: kind, Data: raw})
		}
		push(control.UpdateContext, map[string]any{"source": "workspace", "text": "项目资料"})
		// 工具循环每多请求一次模型，tool-helper 就会重报同源工具索引；同一条
		// 助手消息里只能保留一行「已注入上下文 · workspace」。
		push(control.UpdateContext, map[string]any{"source": "workspace", "text": "项目资料（刷新）"})
		push(control.UpdateContext, map[string]any{"source": "workspace", "text": "项目资料（再刷新）"})
		push(control.UpdateAssistantReasoning, map[string]string{"text": "先看代码，"})
		push(control.UpdateAssistantReasoning, map[string]string{"text": "再修复。"})
		push(session.TypeToolCall, map[string]any{"id": "tool-1", "name": "run_shell", "args": map[string]any{"command": "npm test"}})
		push(control.UpdateToolProgress, map[string]any{
			"call": map[string]any{"id": "tool-1", "name": "run_shell", "args": map[string]any{"command": "npm test"}},
			"text": "正在运行 npm test",
		})
		push(planseam.EventUpdated, map[string]any{
			"title": "修复支付模块",
			"steps": []map[string]any{
				{"content": "定位错误", "status": "completed"},
				{"content": "修复实现", "status": "in_progress"},
			},
		})
		push(session.TypeToolResult, map[string]any{
			"call": map[string]any{"id": "tool-1", "name": "run_shell", "args": map[string]any{"command": "npm test"}},
			"result": map[string]any{
				"status":  "ok",
				"content": []map[string]any{{"kind": "text", "text": "FAIL pay_test.go: expected 200 got 500"}},
			},
		})
		push(session.TypeToolCall, map[string]any{"id": "tool-2", "name": "image_read", "args": map[string]any{"path": "screenshot.png"}})
		push(session.TypeToolResult, map[string]any{
			"call": map[string]any{"id": "tool-2", "name": "image_read", "args": map[string]any{"path": "screenshot.png"}},
			"result": map[string]any{
				"status": "ok",
				"content": []map[string]any{
					{"kind": "text", "text": "返回 1 张图片"},
					{"kind": "image", "mimeType": "image/png", "resource": imgB64},
				},
			},
		})
		push(control.UpdateUsage, map[string]any{
			"model": "deepseek-v4", "inputTokens": 1200, "outputTokens": 340,
			"cacheRead": 200, "contextUsed": 18000, "contextWindow": 100000,
		})
		push(control.UpdateAssistantDelta, map[string]string{"text": "找到原因了，已修复并跑通测试。"})
		push(control.UpdateReview, map[string]any{"action": "remember", "written": 2})
		return control.TurnResult{Text: "找到原因了，已修复并跑通测试。"}, nil
	}

	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	connectAndOpen(t, tt, "富消息")

	focusField(t, tt, "消息输入")
	tt.Type("看看截图")
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatal(err)
	}

	// 对话结束后：过程默认收起为一行，主区域只展示最终报告。
	waitTextUI(t, tt, "找到原因了，已修复并跑通测试。")
	waitTextUI(t, tt, "已完成 · 1 段思考 · 2 个工具 · 计划 1/2")
	waitTextUI(t, tt, "展开过程")
	for _, hidden := range []string{"思考过程", "run_shell", "image_read", "已注入上下文 · workspace"} {
		if tt.HasText(hidden) {
			t.Fatalf("对话结束后过程应默认收起，不应直接显示 %q: %v", hidden, tt.Texts())
		}
	}
	// 任务计划与当前会话用量独立悬浮在输入框上方：即使消息过程收起也始终可见。
	waitTextContaining(t, tt, "任务计划 · 修复支付模块")
	waitTextUI(t, tt, "定位错误")
	waitTextUI(t, tt, "1 / 2")
	waitTextContaining(t, tt, "deepseek-v4 · 输入 1.2k · 输出 340 · 缓存 200")
	waitTextUI(t, tt, "上下文 18%")
	shotUI(t, tt, "mobile-chat-folded.png")

	// 展开过程：注记、思考、工具与计划按原顺序出现，最终报告仍保留在下方。
	if err := tt.Click("展开过程"); err != nil {
		t.Fatalf("展开过程失败: %v", err)
	}
	waitTextContaining(t, tt, "任务计划 · 修复支付模块")
	waitTextUI(t, tt, "定位错误")
	waitTextUI(t, tt, "修复实现")
	waitTextUI(t, tt, "1 / 2")
	// 计划与用量只属于悬浮层，展开消息过程时不会在消息流里重复出现第二份。
	usageLineCount, planTitleCount := 0, 0
	for _, text := range tt.Texts() {
		if strings.Contains(text, "deepseek-v4 · 输入 1.2k") {
			usageLineCount++
		}
		if strings.Contains(text, "任务计划 · 修复支付模块") {
			planTitleCount++
		}
	}
	if usageLineCount != 1 || planTitleCount != 1 {
		t.Fatalf("悬浮计划/用量不应在消息流里重复：usage=%d plan=%d texts=%v", usageLineCount, planTitleCount, tt.Texts())
	}
	waitTextUI(t, tt, "思考过程")
	waitUntil(t, tt, "思考完成态", func() bool { return hasTextContaining(tt, "已思考") })
	waitTextUI(t, tt, "已注入上下文 · workspace")
	msgList := a.chats["s1"].messages.Peek()
	noteCount := 0
	for _, n := range msgList[len(msgList)-1].notes.Peek() {
		if n.text == "已注入上下文 · workspace" {
			noteCount++
		}
	}
	if noteCount != 1 {
		t.Fatalf("同一轮同一来源的上下文注入应折叠为一行，实际 %d 行", noteCount)
	}
	waitTextUI(t, tt, "回顾：记住 2 条")
	waitTextContaining(t, tt, "deepseek-v4 · 输入 1.2k · 输出 340 · 缓存 200")
	waitTextUI(t, tt, "上下文 18%")
	waitTextUI(t, tt, "run_shell")
	waitTextUI(t, tt, "image_read")
	waitTextUI(t, tt, "找到原因了，已修复并跑通测试。")
	shotUI(t, tt, "mobile-chat-rich.png")

	// 展开后思考卡仍需点击才看全文。
	if err := tt.Click("展开思考过程"); err != nil {
		t.Fatalf("展开思考失败: %v", err)
	}
	waitTextUI(t, tt, "先看代码，再修复。")

	// 工具卡：运行中摘要被结果覆盖，展开后可看参数与结果。
	waitTextContaining(t, tt, "FAIL pay_test.go")
	if err := tt.Click("工具 run_shell"); err != nil {
		t.Fatalf("展开工具卡失败: %v", err)
	}
	waitTextUI(t, tt, "参数")
	waitTextUI(t, tt, "结果")
	waitTextContaining(t, tt, "npm test")

	// 图片工具：展示缩略图并可点击全屏预览。
	waitTextUI(t, tt, "image_read")
	if err := tt.Click("工具 image_read"); err != nil {
		t.Fatalf("展开图片工具失败: %v", err)
	}
	waitTextUI(t, tt, "返回 1 张图片")
	waitUntil(t, tt, "出现图片预览入口", func() bool {
		_, ok := tt.Find("预览图片")
		return ok
	})
	shotUI(t, tt, "mobile-chat-tools.png")
	if err := tt.Click("预览图片"); err != nil {
		t.Fatalf("打开图片预览失败: %v", err)
	}
	waitTextUI(t, tt, "图片预览")
	shotUI(t, tt, "mobile-chat-preview.png")
	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("关闭预览失败: %v", err)
	}
	waitUntil(t, tt, "预览关闭", func() bool { return !tt.HasText("图片预览") })

	// 复制回复。
	if err := tt.Click("复制回复"); err != nil {
		t.Fatalf("点击复制失败: %v", err)
	}
	waitTextUI(t, tt, "已复制")

	// 滚回顶部后点摘要行可以收回过程，最终报告仍在。
	for i := 0; i < 4; i++ {
		tt.Scroll(ui.Point{X: 195, Y: 300}, 0, -400)
		tt.Frame()
		tt.Advance(20 * time.Millisecond)
	}
	if err := tt.Click("收起过程"); err != nil {
		t.Fatalf("收起过程失败: %v", err)
	}
	waitUntil(t, tt, "过程重新收起", func() bool {
		return !tt.HasText("思考过程") && !tt.HasText("run_shell") && tt.HasText("找到原因了，已修复并跑通测试。")
	})
}

// TestMobileAskForm 覆盖 ask.request：单选 / 多选 / 补充说明 / 提交，以及自由文本题的跳过。
func TestMobileAskForm(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "提问对话", UpdatedAt: time.Now()})
	var mu sync.Mutex
	var results []map[string]any
	var askCalls int

	fake.promptFn = func(ctx context.Context, sessionID, _ string) (control.TurnResult, error) {
		h := fake.handler("ask.request")
		if h == nil {
			t.Error("没有注册 ask.request 处理器")
			return control.TurnResult{}, nil
		}
		mu.Lock()
		askCalls++
		n := askCalls
		mu.Unlock()
		var params map[string]any
		if n == 1 {
			params = map[string]any{
				"sessionId":      sessionID,
				"timeoutSeconds": 30,
				"questions": []any{
					map[string]any{
						"id": "q1", "question": "要修复哪个模块？",
						"options": []any{
							map[string]any{"id": "a", "label": "支付模块"},
							map[string]any{"id": "b", "label": "订单模块"},
						},
					},
					map[string]any{
						"id": "q2", "question": "需要同步更新测试吗？", "multiple": true, "allowFreeText": true,
						"options": []any{
							map[string]any{"id": "x", "label": "单元测试"},
							map[string]any{"id": "y", "label": "端到端测试"},
						},
					},
				},
			}
		} else {
			params = map[string]any{
				"sessionId": sessionID,
				"questions": []any{
					map[string]any{"id": "q3", "question": "还有别的补充吗？", "allowFreeText": true},
				},
			}
		}
		raw, _ := json.Marshal(params)
		out, err := h(ctx, raw)
		if err != nil {
			return control.TurnResult{}, err
		}
		if m, ok := out.(map[string]any); ok {
			mu.Lock()
			results = append(results, m)
			mu.Unlock()
		}
		reply := "好的，正在修复支付模块。"
		if n > 1 {
			reply = "已跳过。"
		}
		fake.deltaOn(sessionID, reply)
		return control.TurnResult{Text: reply}, nil
	}

	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	connectAndOpen(t, tt, "提问对话")

	focusField(t, tt, "消息输入")
	tt.Type("帮我修复支付模块")
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "A哒 想问你")
	waitTextUI(t, tt, "要修复哪个模块？")
	waitTextUI(t, tt, "第 1 / 2 题")
	// 一题一屏：第二题与提交按钮此时都不在画面里，也没有上一题。
	if tt.HasText("需要同步更新测试吗？") || tt.HasText("上一题") {
		t.Fatalf("第一题不应同屏显示第二题/上一题: %v", tt.Texts())
	}
	if _, ok := accessInfo(tt, "提交"); ok {
		t.Fatal("非最后一题不应显示提交")
	}
	shotUI(t, tt, "mobile-ask.png")

	// 未答点下一题：留在本题并亮提示（桌面端语义）。
	if err := tt.Click("下一题"); err != nil {
		t.Fatalf("点击下一题失败: %v", err)
	}
	waitTextUI(t, tt, "请选择一项或填写回答")
	if !tt.HasText("要修复哪个模块？") {
		t.Fatal("未答时不应前进到下一题")
	}

	// 单选后下一题；上一题回退时已选保留，再前进不丢。
	if err := tt.Click("支付模块"); err != nil {
		t.Fatalf("选择单选失败: %v", err)
	}
	if err := tt.Click("下一题"); err != nil {
		t.Fatalf("点击下一题失败: %v", err)
	}
	waitTextUI(t, tt, "需要同步更新测试吗？")
	waitTextUI(t, tt, "第 2 / 2 题")
	if err := tt.Click("上一题"); err != nil {
		t.Fatalf("点击上一题失败: %v", err)
	}
	waitTextUI(t, tt, "要修复哪个模块？")
	if r, ok := tt.AccessByRole(ui.RoleRadio, "选项 支付模块"); !ok || !r.Checked {
		t.Fatalf("上一题回退后单选应保留选中: %+v ok=%v", r, ok)
	}
	if err := tt.Click("下一题"); err != nil {
		t.Fatalf("再次点击下一题失败: %v", err)
	}
	waitTextUI(t, tt, "需要同步更新测试吗？")
	if err := tt.Click("单元测试"); err != nil {
		t.Fatalf("选择多选失败: %v", err)
	}
	if err := tt.Click("端到端测试"); err != nil {
		t.Fatalf("选择多选失败: %v", err)
	}
	focusField(t, tt, "补充说明")
	tt.Type("顺便跑一下")
	tt.Frame()
	if err := tt.Click("提交"); err != nil {
		t.Fatalf("提交失败: %v", err)
	}
	waitTextUI(t, tt, "好的，正在修复支付模块。")
	waitUntil(t, tt, "提问卡消失", func() bool { return !tt.HasText("A哒 想问你") })

	// 第二轮：无选项的自由文本题，选择跳过。
	focusField(t, tt, "消息输入")
	tt.Type("再确认一下")
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "还有别的补充吗？")
	if err := tt.Click("跳过"); err != nil {
		t.Fatalf("跳过失败: %v", err)
	}
	waitTextUI(t, tt, "已跳过。")

	mu.Lock()
	defer mu.Unlock()
	if len(results) != 2 {
		t.Fatalf("应收到 2 次 ask 响应，实际 %d", len(results))
	}
	first := results[0]
	if first["outcome"] != "answered" {
		t.Fatalf("第一次应为 answered: %+v", first)
	}
	answers, _ := first["answers"].([]map[string]any)
	if len(answers) != 2 {
		t.Fatalf("第一次应有 2 个答案: %+v", first)
	}
	if answers[0]["id"] != "q1" || answers[0]["optionId"] != "a" {
		t.Fatalf("单选答案不符: %+v", answers[0])
	}
	ids, _ := answers[1]["optionIds"].([]string)
	if len(ids) != 2 || ids[0] != "x" || ids[1] != "y" || answers[1]["text"] != "顺便跑一下" {
		t.Fatalf("多选/补充答案不符: %+v", answers[1])
	}
	if results[1]["outcome"] != "cancelled" {
		t.Fatalf("跳过应回传 cancelled: %+v", results[1])
	}
}

// TestMobileCapsAndMe 覆盖「能力」页（工具/插件明细与切换）和「我的」页（复制启动命令）。
func TestMobileCapsAndMe(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "会话一", UpdatedAt: time.Now()})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "已连接")

	// 能力页：工具列表。
	if err := tt.Click("能力"); err != nil {
		t.Fatalf("打开能力页失败: %v", err)
	}
	waitTextUI(t, tt, "Agent 能力")
	waitTextUI(t, tt, "工具 2")
	waitTextUI(t, tt, "插件 2")
	waitTextUI(t, tt, "read_file")
	waitTextUI(t, tt, "读取工作区文件内容")
	waitTextUI(t, tt, "只读")
	waitTextUI(t, tt, "来源 text-helper")
	shotUI(t, tt, "mobile-caps-tools.png")

	// 切到插件。
	if err := tt.Click("插件 2"); err != nil {
		t.Fatalf("切换插件失败: %v", err)
	}
	waitTextUI(t, tt, "图片读取与处理")
	waitTextUI(t, tt, "内置")
	waitTextUI(t, tt, "v0.1.0")
	waitTextUI(t, tt, "3 个工具")
	shotUI(t, tt, "mobile-caps-plugins.png")

	// 我的页：启动命令复制与关于信息。
	if err := tt.Click("我的"); err != nil {
		t.Fatalf("打开我的页失败: %v", err)
	}
	waitTextUI(t, tt, "保存并连接")
	waitTextUI(t, tt, "电脑端连接指引")
	waitTextUI(t, tt, "服务器地址")
	shotUI(t, tt, "mobile-me.png")
	// 滚动到底部再复制启动命令、查看「关于」。
	for i := 0; i < 4; i++ {
		tt.Scroll(ui.Point{X: 195, Y: 500}, 0, 180)
		tt.Frame()
		tt.Advance(20 * time.Millisecond)
	}
	waitTextUI(t, tt, "A哒移动端 0.4.2")
	if err := tt.Click("复制说明"); err != nil {
		t.Fatalf("复制说明失败: %v", err)
	}
	waitTextUI(t, tt, "已复制")
	shotUI(t, tt, "mobile-me-scroll.png")
}

// TestMobilePendingCard 覆盖首页待处理提示：后台会话有待确认权限时首页显示提示卡，点击进入会话。
func TestMobilePendingCard(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "审批对话", UpdatedAt: time.Now()})
	allowed := make(chan control.PermissionDecision, 1)
	fake.promptFn = func(ctx context.Context, sessionID, _ string) (control.TurnResult, error) {
		h := fake.handler(control.MethodSessionPermission)
		raw, _ := json.Marshal(control.PermissionRequest{
			SessionID: sessionID, Tool: "run_shell", Title: "执行 ls",
			Options: []control.PermissionOption{
				{ID: control.OptionAllowOnce, Label: "允许一次", Kind: control.OptionAllowOnce},
				{ID: control.OptionRejectOnce, Label: "拒绝", Kind: control.OptionRejectOnce},
			},
		})
		out, err := h(ctx, raw)
		if err != nil {
			return control.TurnResult{}, err
		}
		if dec, ok := out.(control.PermissionDecision); ok {
			allowed <- dec
		}
		fake.deltaOn(sessionID, "执行完成")
		return control.TurnResult{Text: "执行完成"}, nil
	}

	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	connectAndOpen(t, tt, "审批对话")
	focusField(t, tt, "消息输入")
	tt.Type("列目录")
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "需要审批")

	// 返回首页：应出现待处理提示卡。
	if err := tt.Click("返回"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "有 1 项需要你处理")
	shotUI(t, tt, "mobile-home-pending.png")
	if err := tt.Click("处理待确认事项"); err != nil {
		t.Fatalf("点击待处理失败: %v", err)
	}
	waitTextUI(t, tt, "需要审批")
	if err := tt.Click("允许一次"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "执行完成")
	select {
	case dec := <-allowed:
		if dec.OptionID != control.OptionAllowOnce {
			t.Fatalf("决策不符: %+v", dec)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("未收到权限决策")
	}
}

// TestMobileDarkThemeScreenshot 确认深色主题下首页与聊天页的自定义配色正常。
func TestMobileDarkThemeScreenshot(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "深色会话", UpdatedAt: time.Now()})
	a := newTestApp(t, fake)
	a.setThemeMode(themeDark)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "已连接")
	waitTextUI(t, tt, "深色会话")
	shotUI(t, tt, "mobile-home-dark.png")
	if err := tt.Click("打开会话 深色会话"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "开始对话")
	shotUI(t, tt, "mobile-chat-dark.png")
}

// TestMobileHistoryProcessFoldedByDefault 守住历史回放同样遵守「对话结束收缩过程」：
// 打开旧会话只展示摘要行与最终报告，中间正文/思考/工具都收在过程里。
func TestMobileHistoryProcessFoldedByDefault(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "历史折叠", UpdatedAt: time.Now()})
	fake.loads["s1"] = control.LoadReply{
		Session: control.SessionInfo{ID: "s1", Title: "历史折叠"},
		Updates: []control.Update{
			{Kind: session.TypeUserMessage, Data: json.RawMessage(`{"role":"user","content":[{"kind":"text","text":"历史提问"}]}`)},
			{Kind: session.TypeAssistantMessage, Data: json.RawMessage(`{"message":{"content":[{"kind":"reasoning","text":"先查日志"},{"kind":"text","text":"中间说明"}]}}`)},
			{Kind: session.TypeToolCall, Data: json.RawMessage(`{"id":"t1","name":"read_file","args":{"path":"a.log"}}`)},
			{Kind: session.TypeToolResult, Data: json.RawMessage(`{"call":{"id":"t1","name":"read_file","args":{"path":"a.log"}},"result":{"status":"ok","content":[{"kind":"text","text":"日志内容"}]}}`)},
			{Kind: session.TypeAssistantMessage, Data: json.RawMessage(`{"message":{"content":[{"kind":"text","text":"最终报告"}]}}`)},
			{Kind: session.TypeTurnEnd},
		},
	}
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	waitTextUI(t, tt, "已连接")
	waitUntil(t, tt, "会话列表出现", func() bool { return a.sessions.Peek() != nil || tt.HasText("历史折叠") })
	if err := tt.Click("打开会话 历史折叠"); err != nil {
		t.Fatalf("打开历史会话失败: %v", err)
	}

	waitTextUI(t, tt, "历史提问")
	waitTextUI(t, tt, "最终报告")
	waitTextUI(t, tt, "已完成 · 1 段思考 · 1 个工具")
	for _, hidden := range []string{"中间说明", "先查日志", "read_file", "日志内容"} {
		if tt.HasText(hidden) {
			t.Fatalf("历史回放的已完成对话应默认收起过程，不应显示 %q", hidden)
		}
	}
	if err := tt.Click("展开过程"); err != nil {
		t.Fatalf("展开历史过程失败: %v", err)
	}
	waitTextUI(t, tt, "中间说明")
	waitTextUI(t, tt, "read_file")
	if err := tt.Click("展开思考过程"); err != nil {
		t.Fatalf("展开历史思考失败: %v", err)
	}
	waitTextUI(t, tt, "先查日志")
	waitTextUI(t, tt, "最终报告")
}
