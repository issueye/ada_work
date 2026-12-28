package ui

// 子对话展示(设计稿):子会话抽屉与轮次详情同口径——
// 抽屉头(‹ 返回子代理+子任务标题+档案名/子会话 id+✕)、
// 结论首句置顶框(完整结论可展开)、状态/用时/工具/产出
// 四格、用量 2×2(模型/输入/输出/缓存命中)+费用口径一行、
// 全量过程时间线(筛选 chips+类型标签行式,复用轮次详情
// processEventRowView),底部 steer/续聊输入恒可达、运行中
// 另有停止入口。旧聊天式气泡流整删,不留双路。宽窗右侧
// 抽屉覆盖对话右侧约 560px,窄窗近全宽。数据只认
// SubagentView 投影与 transcript,不动数据与机制:transcript
// 现有 kind 映射 user/info→注入、assistant→正文、tool→工具;
// thinking/reasoning 若后端将来透传直接进思考行,当前无
// 思考记录时筛选明示无记录,不编造。用时思考占比同理:
// 子代理无思考用时数据,只报用时本身。
// 实时刷新:宿主帧 1 秒定时拾取(运行中),筛选/展开真相
// 在宿主字段,按钮节点稳定不逐秒重建。

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

type subagentSnapshot struct {
	Open bool
	// Width 是抽屉宽(宿主帧按窗宽折算:宽窗 560、窄窗
	// 近全宽),走绑定不重建子树。
	Width float32
	// View 是统一投影:头部/结论/状态都读它。
	View           SubagentView
	MetaCells      []bgStatCell
	UsageCells     []bgStatCell
	UsageFee       string
	ConclusionOpen bool
	Process        []bgProcessEvent
	ProcessFilter  int
}

type subagentBridge struct {
	*rkit.Bridge[subagentSnapshot]
	hostCtx *hostui.Context
}

func (u *UI) subagentBridge() *subagentBridge {
	if u.subagentRetained == nil {
		u.subagentRetained = &subagentBridge{
			Bridge: rkit.NewBridge[subagentSnapshot](),
		}
	}
	return u.subagentRetained
}

func (br *subagentBridge) inv() {
	if br.hostCtx != nil {
		br.hostCtx.Invalidate()
	}
}

// subagentDrawerWidth 折算抽屉宽:宽窗约 560px 覆盖对话
// 右侧;窄窗(<900)近全宽,右侧贴边、左侧留 24px 露出
// 主对话一线;极窄不低于 300(或窗宽本身)。
func subagentDrawerWidth(winW float32) float32 {
	if winW <= 0 {
		return 560
	}
	if winW >= sidebarRailBreakpoint {
		return 560
	}
	w := winW - 24
	if w < 300 {
		w = min(winW, 300)
	}
	return w
}

func (u *UI) subagentSnapshotOf(winW float32) *subagentSnapshot {
	d := u.subagentNow()
	v := u.subagentViewNow(time.Now())
	entries := d.Subagent.Transcript
	return &subagentSnapshot{
		Open:           u.subagentUp,
		Width:          subagentDrawerWidth(winW),
		View:           v,
		MetaCells:      subagentMetaCells(v, entries),
		UsageCells:     subagentUsageCells(v),
		UsageFee:       subagentUsageFeeNote(v, u.App.EstimateUsageUSD),
		ConclusionOpen: u.subagentConclusionOpen,
		Process: subagentProcessEvents(entries, func(idx int) bool {
			return u.subagentProcOpen[idx]
		}),
		ProcessFilter: u.subagentProcFilter,
	}
}

// subagentMetaCells 折算四格(与轮次详情同口径):状态带点
// (完成绿/运行靛蓝/失败红/排队超时中断琥珀)、用时(无
// 思考用时数据不报占比)、工具数(投影优先,transcript
// 兜底,失败数附报)、产出文件数(transcript 写入工具
// 去重计数,shell 写入不在内)。
func subagentMetaCells(v SubagentView,
	entries []subagentTranscript) []bgStatCell {
	elapsed := "—"
	if v.Elapsed > 0 {
		elapsed = formatElapsed(v.Elapsed)
	}
	tools, failed := 0, 0
	for _, e := range entries {
		if e.Kind == "tool" {
			tools++
			if subagentToolFailed(e.Status) {
				failed++
			}
		}
	}
	if v.ToolCalls > tools {
		tools = v.ToolCalls
	}
	toolsLabel := strconv.Itoa(tools)
	if failed > 0 {
		toolsLabel += fmt.Sprintf(" · 失败 %d", failed)
	}
	return []bgStatCell{
		{Label: "状态", Value: v.StatusLabel(), HasDot: true,
			Dot: subagentRowTone(v)},
		{Label: "用时", Value: elapsed},
		{Label: "工具", Value: toolsLabel},
		{Label: "产出", Value: fmt.Sprintf("%d 个文件",
			subagentOutputCount(entries))},
	}
}

// subagentUsageCells 折算用量 2×2(模型/输入/输出/缓存
// 命中,口径同 usageCellsOf):无记录明示未记录/—,不编造 0。
func subagentUsageCells(v SubagentView) []bgStatCell {
	model := v.Model
	if model == "" {
		model = "未记录"
	}
	in, out := "—", "—"
	if v.Usage.InputTokens > 0 || v.Usage.OutputTokens > 0 {
		in = app.FormatTokenCount(v.Usage.InputTokens)
		out = app.FormatTokenCount(v.Usage.OutputTokens)
	}
	cache := "未记录"
	if v.Usage.InputTokens > 0 {
		cache = fmt.Sprintf("%d%%",
			v.Usage.CacheRead*100/v.Usage.InputTokens)
	}
	return []bgStatCell{
		{Label: "模型", Value: model},
		{Label: "输入", Value: in},
		{Label: "输出", Value: out},
		{Label: "缓存命中", Value: cache},
	}
}

// subagentUsageFeeNote 是用量下的费用口径一行:配了模型
// 单价显示费用估算,未配明示不估;暂无用量不估。
func subagentUsageFeeNote(v SubagentView,
	estimate func(model string, in, out, cache int) (float64, bool)) string {
	if v.Usage.InputTokens == 0 && v.Usage.OutputTokens == 0 {
		return "暂无用量记录，不估费用"
	}
	if estimate != nil {
		if usd, ok := estimate(v.Model, v.Usage.InputTokens,
			v.Usage.OutputTokens, v.Usage.CacheRead); ok {
			return fmt.Sprintf("费用约 $%.4f（按配置单价估算）", usd)
		}
	}
	return "未配模型单价，不估费用"
}

func subagentToolFailed(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "error", "failed", "denied", "timeout":
		return true
	}
	return false
}

// subagentOutputCount 数产出文件:transcript 里成功的写入
// 类工具(write/create/edit 的 path、apply_patch 的
// Add/Update File)按路径去重;shell 写入无法逐文件统计,
// 不在内(与轮次详情改动段同边界)。
func subagentOutputCount(entries []subagentTranscript) int {
	seen := map[string]bool{}
	for _, e := range entries {
		if e.Kind != "tool" || subagentToolFailed(e.Status) ||
			strings.EqualFold(e.Status, "running") {
			continue
		}
		args := parseToolArgs(e.Args)
		switch strings.ToLower(e.Name) {
		case "write_file", "create_file", "edit_file":
			if path, ok := firstStringArg(args, "path", "file"); ok &&
				strings.TrimSpace(path) != "" {
				seen[strings.TrimSpace(path)] = true
			}
		case "apply_patch":
			patch, _ := firstStringArg(args, "patch", "input", "content")
			for _, line := range strings.Split(patch, "\n") {
				line = strings.TrimSpace(line)
				for _, prefix := range []string{
					"*** Add File: ", "*** Update File: "} {
					if strings.HasPrefix(line, prefix) {
						seen[strings.TrimSpace(
							strings.TrimPrefix(line, prefix))] = true
					}
				}
			}
		}
	}
	return len(seen)
}

// subagentProcessEvents 把 transcript 折成全量过程事件
// (与轮次详情同一行式):user/info→注入(压一行,全文进
// Detail 可展开)、assistant→正文 Markdown 全文、
// thinking/reasoning→思考(折叠摘要+字数)、tool→工具
// (名+主参数+状态,参数与结果进 Detail 可展开)。
// Idx 是 transcript 下标,流式追加不漂移。
func subagentProcessEvents(entries []subagentTranscript,
	open func(idx int) bool) []bgProcessEvent {
	var events []bgProcessEvent
	for i, e := range entries {
		text := strings.TrimSpace(e.Text)
		isOpen := open != nil && open(i)
		switch strings.ToLower(e.Kind) {
		case "user", "info":
			if text == "" {
				continue
			}
			ev := bgProcessEvent{
				Idx: i, Kind: procKindInject, Open: isOpen,
				Text: app.Clip(firstLineOf(text), 72),
			}
			if text != ev.Text {
				ev.Detail = text
			}
			events = append(events, ev)
		case "assistant":
			if text == "" {
				continue
			}
			events = append(events, bgProcessEvent{
				Idx: i, Kind: procKindText, Text: text,
			})
		case "thinking", "reasoning":
			if text == "" {
				continue
			}
			events = append(events, bgProcessEvent{
				Idx: i, Kind: procKindThink, Text: text,
				Summary: app.Clip(text, 72),
				Runes:   len([]rune(text)), Open: isOpen,
			})
		case "tool":
			state := app.ToolDone
			switch {
			case strings.EqualFold(e.Status, "running"):
				state = app.ToolRunning
			case subagentToolFailed(e.Status):
				state = app.ToolFailed
			}
			ev := bgProcessEvent{
				Idx: i, Kind: procKindTool, Name: e.Name,
				Param: toolParamLine(&app.ToolCall{
					Name: e.Name, Args: e.Args}),
				State: int(state), Open: isOpen,
			}
			var detail []string
			if args := strings.TrimSpace(e.Args); args != "" {
				detail = append(detail, args)
			}
			if text != "" {
				detail = append(detail, text)
			} else if state == app.ToolDone {
				detail = append(detail, "(无输出)")
			}
			ev.Detail = strings.Join(detail, "\n")
			events = append(events, ev)
		}
	}
	return events
}

func firstLineOf(text string) string {
	if idx := strings.Index(text, "\n"); idx >= 0 {
		return strings.TrimSpace(text[:idx])
	}
	return text
}

// subagentDrawer 是子代理抽屉入口(宿主帧):Esc 关闭,快照
// 推送,retained 子树常驻挂载(滑入动画靠 Animated)。
func (u *UI) subagentDrawer(c *hostui.Context) {
	br := u.subagentBridge()
	br.hostCtx = c
	if u.subagentUp {
		if c.Shortcut(0, ui.KeyEscape) {
			u.subagentUp = false
			c.Invalidate()
		}
		if u.subagentViewNow(time.Now()).Active() {
			c.MarkSpinnerActive()
			// 真机实时兜底:MarkSpinnerActive 只对无头 Tester
			// 有效,抽屉开着且子代理活跃时排 1 秒定时帧拾取
			// 步数/工具/用时;subTickAt 防重复链。
			now := c.Now()
			if u.subTickAt.IsZero() || !now.Before(u.subTickAt) {
				u.subTickAt = now.Add(bgLiveInterval)
				c.After(bgLiveInterval)
			}
		} else {
			u.subTickAt = time.Time{}
		}
	} else {
		u.subTickAt = time.Time{}
	}
	winW, _ := c.Size()
	br.Push(u.subagentSnapshotOf(winW), theme.TokensOf(c.Beta()))
}

func (br *subagentBridge) drawerView(u *UI) {
	tk := br.Tk
	shown := ui.AnimateTo(func() float32 {
		if v := br.Snap.Get(); v != nil && v.Open {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 220_000_000, Ease: ui.EaseOut})
	ui.Show(func() bool {
		v := br.Snap.Get()
		return (v != nil && v.Open) || shown.Get() > 0.01
	}, func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill),
			s.Position(s.Relative)).Children(func() {
			ui.Box().Style(s.Position(s.Absolute),
				s.Top(TitleBarHeight), s.Right(0), s.Bottom(0),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					w := float32(560)
					if v := br.Snap.Get(); v != nil && v.Width > 0 {
						w = v.Width
					}
					return s.Of(s.Width(w),
						s.Background(t.BgElevated),
						s.TextColor(t.Text),
						s.BorderWidth(style.Pad(0, 0, 0, 1)),
						s.BorderColor(t.BorderSecondary),
						s.BorderStyle(s.Solid),
						s.Shadow(s.BoxShadow{X: -10, Blur: 28,
							Color: s.Hex("#000000").Alpha(0.20)}),
						s.TranslatePercent(100*(1-shown.Get()), 0))
				})).OnClick(func() {}).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill),
					s.Justify(s.Start)).Children(func() {
					br.drawerHeader(u)
					br.drawerBody(u)
				})
			})
		})
	})
}

// drawerHeader 是抽屉头:‹ 返回子代理(关抽屉回子代理
// 列表/对话)+✕,下接子任务标题与档案名/子会话 id。
func (br *subagentBridge) drawerHeader(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.NoShrink(true), s.Width(s.Fill),
		s.Padding(style.Pad(spaceLG, space2XL, spaceSM, space2XL)),
		s.Gap(spaceXS), s.Justify(s.Start)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			plainTextButtonRetained(tk, "‹ 返回子代理", func() {
				u.subagentUp = false
				br.inv()
			})
			ui.Box().Style(s.Grow(1), s.MinWidth(0))
			rkit.IconButton(tk, lucide.X(), "关闭子会话抽屉", false, func() {
				u.subagentUp = false
				br.inv()
			})
		})
		ui.Text(func() string {
			if v := br.Snap.Get(); v != nil {
				return v.View.Title()
			}
			return "子任务"
		}).Style(s.FontSize(15), s.FontWeight(s.Weight(600)),
			s.SingleLine(true), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		ui.Text(func() string {
			v := br.Snap.Get()
			if v == nil {
				return ""
			}
			var parts []string
			if v.View.Agent != "" {
				parts = append(parts, v.View.Agent)
			}
			if v.View.ChildSessionID != "" {
				parts = append(parts, "子会话 "+v.View.ChildSessionID)
			}
			if len(parts) == 0 {
				return "子会话"
			}
			return strings.Join(parts, " · ")
		}).Style(s.FontSize(fontCaption), s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextTertiary
			}))
	})
}

// drawerBody 是单一滚动区+固定 footer:结论/四格/用量/
// 全量过程同进一条 ScrollView,底部 steer/续聊恒可达。
// FollowEnd 只在排队/运行中挂(跟随最新过程);已结束不挂,
// 打开停在顶部先看结论。DynamicOn 按子任务身份+活跃态
// 重建滚动区:换子任务或运行转结束时滚动位置按新语义
// 重置,运行中条目追加不换键,FollowEnd 持续跟随。
func (br *subagentBridge) drawerBody(u *UI) {
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		ui.DynamicOn(func() string {
			v := br.Snap.Get()
			if v == nil {
				return ""
			}
			state := "done"
			if v.View.Active() {
				state = "active"
			}
			return v.View.Key + "\x00" + strconv.Itoa(v.View.SessionID) +
				"\x00" + strconv.Itoa(v.View.TurnID) + "\x00" +
				v.View.CallID + "\x00" + state
		}, func(key string) {
			sv := ui.ScrollView()
			if strings.HasSuffix(key, "\x00active") {
				sv = sv.FollowEnd()
			}
			sv.Style(s.Grow(1), s.MinHeight(0),
				s.Width(s.Fill)).Children(func() {
				br.drawerScrollContent(u)
			})
		})
		rkit.Divider(br.Tk)
		br.drawerFooter(u)
	})
}

// drawerScrollContent 是滚动区内容:结论置顶框+四格+用量
// 2×2 与费用行+全量过程时间线。
func (br *subagentBridge) drawerScrollContent(u *UI) {
	tk := br.Tk
	ui.Column().Style(
		s.Padding(style.Pad(spaceLG, space2XL, spaceXL, space2XL)),
		s.Gap(spaceLG), s.Width(s.Fill), s.Justify(s.Start),
	).Children(func() {
		br.conclusionBox(u)
		// 运行中活动一行(结论框只在已结束出现)。
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.View.Active() && v.View.Activity != ""
		}, func() {
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.View.Activity
				}
				return ""
			}).Style(s.FontSize(13), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
		})
		ui.DynamicOn(func() string {
			v := br.Snap.Get()
			if v == nil {
				return ""
			}
			return fmt.Sprintf("%+v", v.MetaCells)
		}, func(string) {
			if v := br.snap(); v != nil {
				statGridRetained(tk, v.MetaCells, false, true)
			}
		})
		ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			ui.DynamicOn(func() string {
				v := br.Snap.Get()
				if v == nil {
					return ""
				}
				return fmt.Sprintf("%+v", v.UsageCells)
			}, func(string) {
				if v := br.snap(); v != nil {
					statGridRetained(tk, v.UsageCells, false, false)
				}
			})
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.UsageFee
				}
				return ""
			}).Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
		br.processSection(u)
	})
}

// conclusionBox 是结论置顶框:结论首句一行置顶,完整结论
// 可展开(Markdown 全文);结论即首句时不给展开钮。展开
// 真相在宿主,按钮节点稳定。
func (br *subagentBridge) conclusionBox(u *UI) {
	tk := br.Tk
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && !v.View.Active() && v.View.Conclusion != ""
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Radius(6),
			s.Gap(spaceSM), s.Justify(s.Start),
			s.Padding(style.Pad(spaceLG, spaceXL)),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(
					s.Background(t.BgContainerSecondary),
					s.BorderWidth(style.Pad(1)),
					s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid))
			})).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Text("结论").Style(s.FontSize(fontCaption),
					s.FontWeight(s.Weight(600)),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
				ui.Box().Style(s.Grow(1), s.MinWidth(0))
				textActionBound(tk, "展开完整结论",
					func() string {
						if v := br.Snap.Get(); v != nil &&
							v.ConclusionOpen {
							return "收起 ›"
						}
						return "展开 ›"
					},
					func() bool {
						v := br.Snap.Get()
						return v != nil &&
							strings.TrimSpace(v.View.Conclusion) !=
								strings.TrimSpace(v.View.ConclusionFirst)
					},
					func() {
						u.subagentConclusionOpen = !u.subagentConclusionOpen
						br.inv()
					})
			})
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.View.ConclusionFirst
				}
				return ""
			}).Style(s.FontSize(13), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.Text
				}))
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.ConclusionOpen
			}, func() {
				ui.DynamicOn(func() string {
					if v := br.Snap.Get(); v != nil {
						return v.View.Conclusion
					}
					return ""
				}, func(conclusion string) {
					markdownRetained(tk, conclusion, markdownProps{})
				})
			})
		})
	})
}

// processSection 是全量过程时间线段:段头「全量过程 N 步」+
// 筛选 chips(全部/正文/思考/工具/注入,按钮节点稳定、
// 选中态走绑定),下接类型标签行式事件(复用轮次详情行)。
// 筛选只隐行不改步数;无记录/该类无记录明示一行。
func (br *subagentBridge) processSection(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.Width(s.Fill)).Children(func() {
			ui.Text("全量过程").Style(s.FontSize(13),
				s.FontWeight(s.Weight(600)), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.Text
				}))
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return fmt.Sprintf("%d 步", len(v.Process))
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
			ui.Box().Style(s.Grow(1), s.MinWidth(0))
			for kind, label := range procFilterLabels {
				kind := kind
				processFilterChipView(tk, label,
					"子会话过程筛选·"+label,
					func() bool {
						v := br.Snap.Get()
						return v != nil && v.ProcessFilter == kind
					}, func() {
						u.subagentProcFilter = kind
						br.inv()
					})
			}
		})
		rkit.Divider(tk)
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && len(v.Process) == 0
		}, func() {
			ui.Text(func() string {
				v := br.Snap.Get()
				if v == nil {
					return "没有可回放的内容。"
				}
				switch v.View.Status {
				case SubagentQueued:
					return "子任务已派发,排队等待执行,启动后这里实时显示过程。"
				case SubagentRunning:
					return "子代理已启动,正在等待第一条记录…"
				}
				return "没有可回放的内容。"
			}).Style(s.FontSize(13), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			if v == nil || v.ProcessFilter == procFilterAll ||
				len(v.Process) == 0 {
				return false
			}
			for _, ev := range v.Process {
				if ev.Kind == v.ProcessFilter {
					return false
				}
			}
			return true
		}, func() {
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil &&
					v.ProcessFilter >= procKindText &&
					v.ProcessFilter <= procKindInject {
					return "本子会话没有" +
						procFilterLabels[v.ProcessFilter] + "记录。"
				}
				return ""
			}).Style(s.FontSize(13), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
		})
		type procRow struct {
			Ev    bgProcessEvent
			First bool
			Last  bool
		}
		ui.Column().Style(s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			ui.For(func() []procRow {
				v := br.Snap.Get()
				if v == nil {
					return nil
				}
				var rows []procRow
				for _, ev := range v.Process {
					if v.ProcessFilter == procFilterAll ||
						ev.Kind == v.ProcessFilter {
						rows = append(rows, procRow{Ev: ev})
					}
				}
				if len(rows) > 0 {
					rows[0].First = true
					rows[len(rows)-1].Last = true
				}
				return rows
			}, func(r procRow) int { return r.Ev.Idx },
				func(r procRow) {
					ui.DynamicOn(func() string {
						v := br.Snap.Get()
						if v == nil {
							return ""
						}
						for _, ev := range v.Process {
							if ev.Idx == r.Ev.Idx {
								return fmt.Sprintf("%+v|%v|%v",
									ev, r.First, r.Last)
							}
						}
						return ""
					}, func(string) {
						v := br.snap()
						if v == nil {
							return
						}
						for _, ev := range v.Process {
							if ev.Idx == r.Ev.Idx {
								processEventRowView(tk, ev,
									r.First, r.Last, "子会话",
									func(ev bgProcessEvent) {
										if u.subagentProcOpen == nil {
											u.subagentProcOpen = map[int]bool{}
										}
										u.subagentProcOpen[ev.Idx] =
											!u.subagentProcOpen[ev.Idx]
										br.inv()
									})
								return
							}
						}
					})
				})
		})
	})
}

// drawerFooter 按状态分流:排队/运行中走 steer 发消息
// (送达状态明示)+单独停止该子代理;已结束走续聊输入,
// 父轮运行中明示互斥等待,不做假按钮。底部恒可达。
func (br *subagentBridge) drawerFooter(u *UI) {
	tk := br.Tk
	field := newDraftField(u.subagentDraft, func() string {
		// 续聊草稿在宿主字段;发送后清空经 Watch 同步回输入框。
		_ = br.Snap.Get()
		return u.subagentDraft
	})
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return "idle"
		}
		if v.View.Active() {
			return "active"
		}
		if v.View.ParentRunning {
			return "parent-running"
		}
		if !v.View.CanSend {
			return "no-send"
		}
		return "idle"
	}, func(key string) {
		switch key {
		case "active":
			ui.Column().Style(s.NoShrink(true),
				s.Padding(style.Pad(spaceLG, space2XL, spaceXL, space2XL)),
				s.Gap(spaceSM), s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
				if snap := br.snap(); snap != nil && snap.View.SteerNote != "" {
					note := snap.View.SteerNote
					ui.Text(note).Style(s.FontSize(fontCaption),
						s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextSecondary
						}))
				}
				ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center),
					s.Width(s.Fill)).Children(func() {
					ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						field.input(tk, "给运行中子代理发消息",
							"继续发消息给这个子代理…",
							func(v string) { u.subagentDraft = v }, br.inv)
					})
					rkit.Button(tk, "发送", rkit.BtnPrimary, func() {
						text := strings.TrimSpace(u.subagentDraft)
						if text == "" {
							return
						}
						delivery, err := u.App.SteerSubagent(u.subagentSessionID,
							u.subagentTurn, u.subagentToolID, text)
						if err != nil {
							br.toastError("发送失败,未送达", err.Error())
							br.inv()
							return
						}
						u.subagentDraft = ""
						if br.hostCtx != nil {
							title := "已送达子会话,下一步读到"
							if delivery == "queued" {
								title = "已排入,子代理启动后送达"
							}
							hostui.ShowToast(br.hostCtx, hostui.ToastProps{
								Title: title, Type: hostui.ToastSuccess,
							})
						}
						br.inv()
					})
					rkit.Button(tk, "停止子代理", rkit.BtnOutline, func() {
						if _, err := u.App.StopSubagent(u.subagentSessionID,
							u.subagentTurn, u.subagentToolID); err != nil {
							br.toastError("停止子代理失败", err.Error())
						}
						br.inv()
					})
				})
			})
		case "parent-running", "no-send":
			note := "主轮正在执行，续聊需等主轮结束（防与主轮续派同一子会话并发）。"
			if key == "no-send" {
				note = "这个子任务没有子会话 id，不能续聊；可在主对话里重新派发。"
			}
			ui.Row().Style(s.NoShrink(true),
				s.Padding(style.Pad(spaceLG, space2XL, spaceXL, space2XL)),
				s.Width(s.Fill)).Children(func() {
				ui.Text(note).Style(s.FontSize(fontCaption),
					s.LineHeight(1.5),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
		default:
			ui.Row().Style(s.NoShrink(true),
				s.Padding(style.Pad(spaceLG, space2XL, spaceXL, space2XL)),
				s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					field.input(tk, "子会话续聊",
						"继续发消息给这个子代理…",
						func(v string) { u.subagentDraft = v }, br.inv)
				})
				rkit.Button(tk, "发送", rkit.BtnPrimary, func() {
					text := strings.TrimSpace(u.subagentDraft)
					if text == "" {
						return
					}
					if err := u.App.ContinueSubagent(u.subagentSessionID,
						u.subagentTurn, u.subagentToolID, text); err != nil {
						br.toastError("续聊发送失败", err.Error())
						return
					}
					u.subagentDraft = ""
					br.inv()
				})
			})
		}
	})
}

func (br *subagentBridge) snap() *subagentSnapshot { return br.Snap.Peek() }

// toastError 经宿主帧发错误 toast。
func (br *subagentBridge) toastError(title, desc string) {
	if br.hostCtx != nil {
		hostui.ShowToast(br.hostCtx, hostui.ToastProps{
			Title: title, Description: desc, Type: hostui.ToastError,
		})
	}
}
