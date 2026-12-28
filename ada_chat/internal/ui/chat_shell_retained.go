package ui

// 对话骨架真保留式(批 E 第五轮):欢迎空态、标题栏下发丝线、
// 状态条、消息区+输入区布局、右上任务浮层插件槽、检查器
// 停靠列/底部 sheet、回到底部浮钮。标题栏/消息流/输入区
// 各自的 retained 视图直接挂进本骨架;宿主帧只折算各桥
// 快照并挂本骨架一处。检查器(信息架构批1)宽窗右侧单一
// 停靠列 360px,窄窗底部 sheet 入流在输入区之上;旧子代理/
// 工作台停靠形态保留但与检查器不并存,body 在页签内复用。

import (
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	"ada_chat/internal/hostui"
	chatplugins "ada_chat/internal/plugins"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// chatOverlayWidth 是消息区右上角浮动插槽的宽度;展开的插件卡
// 按 100% 填满它,收起的插件只画一枚图标并自己靠右对齐。
// chatOverlayTopMargin 让浮窗离标题分隔线留一点呼吸;
// chatOverlayRightMargin 只留 8 DIP,让右侧浮动插件贴着对话区
// 右边缘停靠,而不是悬在消息中间。
const (
	chatOverlayWidth       float32 = 288
	chatOverlayTopMargin   float32 = 16
	chatOverlayRightMargin float32 = 8
)

// workbenchPanelWidth 是宽窗停靠面板宽(入流,对话列收窄);
// 窄窗(<900)全宽抽屉覆盖,不挤正文。
const workbenchPanelWidth float32 = 400

type workbenchFileSnap struct {
	Name    string
	Path    string
	Content string
	Exists  bool
	// HasContent 表示有实质内容(去种子注释/标题后非空),
	// 页签点标记;plan 是宿主快照恒不标。
	HasContent bool
	Size       int64
	ModTime    time.Time
}

type chatShellSnapshot struct {
	HasSession    bool
	SidebarOpen   bool
	CreateLabel   string
	ScrollAway    bool
	TodoOverlay   bool
	OverlaySlot   string
	WorkbenchOpen bool
	// WorkbenchDocked/Narrow:宽窗停靠列/窄窗全宽抽屉。
	WorkbenchDocked bool
	WorkbenchNarrow bool
	WorkbenchDir    string
	WorkbenchFile   string
	WorkbenchRaw    bool
	Workbench       []workbenchFileSnap
	// WorkbenchStepOpen 是 plan 步骤证据展开态(键 目录+步),
	// prepare 时克隆下发,等值跳过不被原地改 map 骗过。
	WorkbenchStepOpen map[string]bool
	// WorkbenchPreview 是「在工作台中预览」的非四文件覆盖态。
	WorkbenchPreview *workbenchFileSnap
	// SubPanelDocked 是子代理面板宽窗停靠列开合(批2 旧形态,
	// 检查器打开时不并存)。
	SubPanelDocked bool
	// InspectorDocked/Sheet 是检查器宽窗停靠列/窄窗底部
	// sheet(信息架构批1,单一停靠位)。
	InspectorDocked bool
	InspectorSheet  bool
	// StatusBar 是头部下状态条(执行中/最新轮异常),空闲 nil。
	StatusBar *statusBarSnap
}

type chatShellBridge struct {
	*rkit.Bridge[chatShellSnapshot]
	hostCtx *hostui.Context
}

func (u *UI) chatShellBridge() *chatShellBridge {
	if u.chatShellRetained == nil {
		u.chatShellRetained = &chatShellBridge{
			Bridge: rkit.NewBridge[chatShellSnapshot](),
		}
	}
	return u.chatShellBridgeValue()
}

func (u *UI) chatShellBridgeValue() *chatShellBridge { return u.chatShellRetained }

func (br *chatShellBridge) inv() {
	if br.hostCtx != nil {
		br.hostCtx.Invalidate()
	}
}

func (br *chatShellBridge) snap() *chatShellSnapshot {
	if v := br.Snap.Peek(); v != nil {
		return v
	}
	return &chatShellSnapshot{}
}

// workbenchHasContent 判断工作台文件有无实质内容:剥掉
// HTML 注释(与渲染同口径)再去标题行与空行,还有正文
// 才算(种子模板不标点)。
func workbenchHasContent(content string) bool {
	for _, line := range strings.Split(
		stripHTMLComments(content), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		return true
	}
	return false
}

// prepareChatShell 折算骨架快照:工作台文件只在面板开着时读,
// 插件槽只带成员 id 串。
func (u *UI) prepareChatShell(c *hostui.Context, tk *theme.Tokens) {
	br := u.chatShellBridge()
	br.hostCtx = c
	winW, _ := c.Size()
	snap := &chatShellSnapshot{
		SidebarOpen: u.sidebarOpen,
		CreateLabel: u.createButtonLabel(),
		ScrollAway:  u.scrollAway,
		TodoOverlay: u.todoOverlayOpen,
		// 宽窗停靠、窄窗底部 sheet(覆盖层),同一开合状态;
		// 检查器打开时旧形态不并存(单一停靠列)。
		SubPanelDocked: u.subPanelOpen && !u.inspectorOpen &&
			winW >= subPanelNarrowBelow,
		InspectorDocked: u.inspectorOpen && winW >= subPanelNarrowBelow,
		InspectorSheet: u.inspectorOpen && winW > 0 &&
			winW < subPanelNarrowBelow,
	}
	if sess := u.App.Current(); sess != nil {
		snap.HasSession = true
		snap.StatusBar = u.statusBarSnapshotOf(sess, time.Now())
		hasWB := u.App.HasTaskWorkbench(sess.BotID, sess.ID)
		// 工作台快照:旧停靠形态或检查器产出页签打开时折算
		// (产出页签复用同一 body);停靠/抽屉形态只归旧入口,
		// 检查器打开时不双列。
		if (u.workbenchOpen || u.inspectorOutputOpen()) &&
			(hasWB || u.workbenchPreview != "") {
			dir := u.App.TaskWorkbenchDir(sess.BotID, sess.ID)
			snap.WorkbenchOpen = true
			snap.WorkbenchDocked = u.workbenchOpen && !u.inspectorOpen &&
				winW >= subPanelNarrowBelow
			snap.WorkbenchNarrow = u.workbenchOpen && !u.inspectorOpen &&
				winW < subPanelNarrowBelow
			snap.WorkbenchDir = dir
			snap.WorkbenchRaw = u.workbenchRaw
			if len(u.workbenchStepOpen) > 0 {
				snap.WorkbenchStepOpen = make(
					map[string]bool, len(u.workbenchStepOpen))
				for k, v := range u.workbenchStepOpen {
					snap.WorkbenchStepOpen[k] = v
				}
			}
			if hasWB {
				files := u.App.ReadTaskWorkbench(sess.BotID, sess.ID)
				if u.workbenchFile == "" {
					// 默认落 deliverable(产物证据),缺失退首个。
					u.workbenchFile = files[0].Name
					for _, f := range files {
						if f.Name == "deliverable.md" && f.Exists {
							u.workbenchFile = f.Name
						}
					}
				}
				for _, f := range files {
					fs := workbenchFileSnap{
						Name: f.Name, Content: f.Content,
						Exists: f.Exists,
						Path:   filepath.Join(dir, f.Name),
					}
					if f.Name != "plan.md" {
						fs.HasContent = f.Exists &&
							workbenchHasContent(f.Content)
					}
					if st, err := os.Stat(fs.Path); err == nil {
						fs.Size, fs.ModTime = st.Size(), st.ModTime()
					}
					snap.Workbench = append(snap.Workbench, fs)
				}
			}
			snap.WorkbenchFile = u.workbenchFile
			if u.workbenchPreview != "" {
				pv := &workbenchFileSnap{
					Name: filepath.Base(u.workbenchPreview),
					Path: u.workbenchPreview,
				}
				if st, err := os.Stat(pv.Path); err == nil && !st.IsDir() {
					pv.Exists = true
					pv.Size, pv.ModTime = st.Size(), st.ModTime()
					if raw, err := os.ReadFile(pv.Path); err == nil {
						pv.Content = string(raw)
						if len(pv.Content) > 64<<10 {
							pv.Content = pv.Content[:64<<10] +
								"\n…(文件过长,只读预览已截断,全文在文件里)"
						}
					}
				}
				snap.WorkbenchPreview = pv
				if snap.WorkbenchDir == "" || !hasWB {
					snap.WorkbenchDir = filepath.Dir(pv.Path)
				}
			}
		}
	}
	if u.Plugins != nil {
		snap.OverlaySlot = u.Plugins.SlotViewIDs(chatplugins.SlotChatOverlayTopRight)
	}
	br.Push(snap, tk)
}

func (br *chatShellBridge) view(u *UI) {
	br.Builds++
	tk := br.Tk
	// 主区全幅铺开,不套圆角卡片外框;与侧栏之间只留一条发丝线,
	// 分层靠底色与分隔线(原 pageFrame 口径,仅对话页)。
	ui.Column().Style(
		s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Overflow(s.Clip),
		s.Justify(s.Start),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			attrs := []s.Attr{s.Background(t.BgContainer)}
			if v := br.Snap.Get(); v != nil && v.SidebarOpen {
				attrs = append(attrs,
					s.BorderWidth(style.Pad(0, 0, 0, 1)),
					s.BorderColor(t.Border), s.BorderStyle(s.Solid))
			}
			return s.Of(attrs...)
		}),
	).Children(func() {
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.HasSession
		}, func() {
			br.chatColumnRetained(u, tk)
		}, func() {
			br.welcomeRetained(u, tk)
		})
	})
}

// welcomeRetained 是没有任何对话时的空工作台:没有预置聊天,
// 只引导添加机器人。
func (br *chatShellBridge) welcomeRetained(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center),
		s.Justify(s.Center), s.Padding(style.Pad(design.Space4XL)),
	).Children(func() {
		ui.DynamicOn(func() string {
			if v := br.Snap.Get(); v != nil {
				return v.CreateLabel
			}
			return ""
		}, func(label string) {
			rkit.EmptyState(tk, lucide.Bot(), "还没有对话",
				"添加一个机器人，选择它的工作目录。消息会交给那个工作区里的进程。",
				func() {
					rkit.Button(tk, label, rkit.BtnPrimary, func() {
						u.openBotDialog()
						br.inv()
					})
				})
		})
	})
}

func (br *chatShellBridge) chatColumnRetained(u *UI, tk *ui.Signal[*theme.Tokens]) {
	// 标题栏铺满整张卡,下面消息+输入框+停靠面板。相对定位
	// 锚住窄窗工作台全宽抽屉(覆盖标题栏以下整区)。
	ui.Column().Style(
		s.Grow(1), s.MinHeight(0), s.MinWidth(0),
		s.Position(s.Relative), s.Justify(s.Start),
	).Children(func() {
		u.chatHeaderBridge().view(u)
		rkit.Divider(tk)
		br.statusBarRetained(u, tk)
		ui.Row().Style(
			s.Grow(1), s.MinHeight(0), s.Align(s.Stretch),
		).Children(func() {
			ui.Column().Style(
				s.Grow(1), s.MinWidth(0), s.Justify(s.Start),
			).Children(func() {
				// 消息区:相对定位锚住右上浮层与回到底部浮钮,
				// 两者绝对定位不进布局、不挤动消息与输入框。
				ui.Column().Style(
					s.Grow(1), s.MinHeight(0), s.Align(s.Center),
					s.Position(s.Relative), s.Justify(s.Start),
				).Children(func() {
					ui.Column().Style(
						s.Grow(1), s.MinHeight(0),
						s.Width(conversationWidth), s.MaxWidth(s.Percent(100)),
						s.Justify(s.Start),
					).Children(func() {
						u.transcriptBridge().view(u)
					})
					br.scrollToEndRetained(u, tk)
					br.chatOverlayRetained(u)
				})
				// 窄窗检查器底部 sheet 入流:其下是队列与
				// 输入区,不被覆盖(信息架构批1)。
				ui.Show(func() bool {
					v := br.Snap.Get()
					return v != nil && v.InspectorSheet
				}, func() {
					u.inspectorBridge().sheetView(u)
				})
				u.composerBridge().view(u)
			})
			// 工作台宽窗停靠列入流(对话列收窄),子代理停靠在其后。
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.WorkbenchDocked
			}, func() {
				br.workbenchDockRetained(u, tk)
			})
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.SubPanelDocked
			}, func() {
				u.subPanelBridge().dockView(u)
			})
			// 检查器宽窗单一停靠列 360px(旧停靠形态打开
			// 检查器时已收起,不双列)。
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.InspectorDocked
			}, func() {
				u.inspectorBridge().dockView(u)
			})
		})
		// 窄窗工作台全宽抽屉:覆盖标题栏以下整区,关闭回对话。
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.WorkbenchNarrow
		}, func() {
			br.workbenchDrawerRetained(u, tk)
		})
	})
}

// statusBarRetained 是头部下状态条(信息架构批1):执行中
// 或最新轮异常时 32px 一行(状态点+活动/异常+停止本轮或
// 查看异常),空闲不占位。对话内状态行本批保留(批3 再收),
// 状态条承载当前活动,两者不抢位:状态行是轮次内入口。
func (br *chatShellBridge) statusBarRetained(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && v.StatusBar != nil
	}, func() {
		ui.DynamicOn(func() string {
			v := br.snap()
			if v.StatusBar == nil {
				return ""
			}
			return v.StatusBar.Text + "|" +
				strconv.Itoa(v.StatusBar.Tone) + "|" +
				strconv.FormatBool(v.StatusBar.Running)
		}, func(string) {
			bar := br.snap().StatusBar
			if bar == nil {
				return
			}
			ui.Row().Style(
				s.Height(statusBarHeight), s.NoShrink(true),
				s.Width(s.Fill), s.Align(s.Center),
				s.Gap(spaceMD),
				s.Padding(style.Pad(0, space2XL)),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					bg := t.WarningBg
					if bar.Tone >= 2 {
						bg = t.ErrorBg
					}
					return s.Of(s.Background(bg),
						s.BorderWidth(style.Pad(0, 0, 1, 0)),
						s.BorderColor(t.BorderSecondary),
						s.BorderStyle(s.Solid))
				}),
			).Children(func() {
				ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						t := tk.Get()
						if bar.Tone >= 2 {
							return s.Background(t.Error)
						}
						return s.Background(t.Warning)
					}))
				ui.Text(bar.Text).Style(s.FontSize(12),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.Text
					}))
				if bar.Running {
					plainTextButtonRetained(tk, "停止本轮", func() {
						if u.App.StopTurn() && br.hostCtx != nil {
							hostui.ShowToast(br.hostCtx,
								hostui.ToastProps{
									Title: "已停止生成",
									Type:  hostui.ToastInfo,
								})
						}
						br.inv()
					})
				} else {
					plainTextButtonRetained(tk, "查看异常 ›", func() {
						u.openInspector(inspectorTabRun)
						br.inv()
					})
				}
			})
		})
	})
}

// scrollToEndRetained 是消息区底部中央的浮动按钮:列表不在
// 末尾时出现,点击回到底部;位于输入框正上方,不占消息布局。
func (br *chatShellBridge) scrollToEndRetained(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && v.ScrollAway
	}, func() {
		ui.ButtonBase().Label("回到底部").OnClick(func() {
			u.transcriptBridge().scroll.ScrollTo(0, math.MaxFloat32, ui.Smooth)
			u.scrollAway = false
			br.inv()
		}).Style(
			s.Position(s.Absolute), s.Left(s.Percent(50)),
			s.Bottom(space10), s.TranslatePercent(-50, 0), s.ZIndex(2),
			s.Width(32), s.Height(32), s.Radius(16), s.NoShrink(true),
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.Background(t.BgElevated),
					s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid), s.TextColor(t.TextSecondary),
					s.Hover(s.Background(t.PrimaryBg)))
			}),
		).Children(func() {
			ui.Icon(lucide.ChevronDown()).Style(
				s.Width(15), s.Height(15), s.NoShrink(true))
		})
	})
}

// chatOverlayRetained 把 chat.overlay.top_right 的插件视图浮在
// 消息区右上角:绝对定位退出布局,不盖出占位、不挤动消息与
// 输入框;各卡自己在「当前会话无关」时整卡不渲染,宿主不为
// 某张卡判断业务条件。浮层默认收起,检查器运行页签计划段
// 开关展开;浮卡贴消息区右缘。
func (br *chatShellBridge) chatOverlayRetained(u *UI) {
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && v.TodoOverlay && v.OverlaySlot != ""
	}, func() {
		ui.Column().Style(
			s.Position(s.Absolute), s.Top(chatOverlayTopMargin),
			s.Right(chatOverlayRightMargin), s.ZIndex(2),
			s.Width(chatOverlayWidth), s.Gap(spaceLG), s.NoShrink(true),
			s.Justify(s.Start),
		).Children(func() {
			ui.DynamicOn(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.OverlaySlot
				}
				return ""
			}, func(string) {
				if u.Plugins != nil {
					u.Plugins.DrawRetained(chatplugins.SlotChatOverlayTopRight)
				}
			})
		})
	})
}

// workbenchDockRetained 是宽窗右侧停靠面板(入流,高度撑满,
// 左发丝线分界);workbenchDrawerRetained 是窄窗全宽抽屉
// (覆盖标题栏以下整区)。两者共用 workbenchBodyRetained。
func (br *chatShellBridge) workbenchDockRetained(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.Column().Style(
		s.Width(workbenchPanelWidth), s.NoShrink(true),
		s.Height(s.Fill), s.MinHeight(0), s.Justify(s.Start),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.Background(t.BgContainer),
				s.BorderWidth(style.Pad(0, 0, 0, 1)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		br.workbenchBodyRetained(u, tk)
	})
}

func (br *chatShellBridge) workbenchDrawerRetained(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.Column().Style(
		s.Position(s.Absolute), s.Left(0), s.Right(0),
		s.Top(chatHeaderHeight+1), s.Bottom(0), s.ZIndex(4),
		s.Justify(s.Start),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Background(t.BgContainer)
		}),
	).Children(func() {
		br.workbenchBodyRetained(u, tk)
	})
}

// workbenchDirDisplay 路径行展示形:工作台目录只留
// data/tasks/session-N/ 尾段,其余目录原样+尾斜杠。
func workbenchDirDisplay(dir string) string {
	slash := filepath.ToSlash(dir)
	if i := strings.Index(slash, "/data/tasks/"); i >= 0 {
		return slash[i+1:] + "/"
	}
	return slash + "/"
}

// workbenchTabLabel 页签名:四文件中文名(计划/笔记/错误/
// 交付物,文件名进 tooltip),其余去 .md。
func workbenchTabLabel(name string) string {
	switch name {
	case "plan.md":
		return "计划"
	case "notes.md":
		return "笔记"
	case "errors.md":
		return "错误"
	case "deliverable.md":
		return "交付物"
	}
	return strings.TrimSuffix(name, ".md")
}

// workbenchBodyRetained 是停靠面板本体:头部「任务工作台」+
// 打开目录/关闭、路径行、四文件页签(有内容点标记)+预览页签、
// 渲染/原文切换+复制/打开文件、正文滚动(Markdown 渲染复用
// markdownRetained,deliverable 默认渲染)、底部文件元信息。
// 只读不编辑,弹窗深度 0。
func (br *chatShellBridge) workbenchBodyRetained(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		var b strings.Builder
		b.WriteString(v.WorkbenchDir + "\x00" + v.WorkbenchFile +
			"\x00" + strconv.FormatBool(v.WorkbenchRaw))
		for _, f := range v.Workbench {
			b.WriteString("\x00" + f.Name + "\x00" +
				strconv.FormatBool(f.Exists) + "\x00" +
				strconv.FormatBool(f.HasContent) + "\x00" + f.Content)
		}
		if v.WorkbenchPreview != nil {
			b.WriteString("\x00preview\x00" + v.WorkbenchPreview.Path +
				"\x00" + v.WorkbenchPreview.Content)
		}
		var open []string
		for k, on := range v.WorkbenchStepOpen {
			if on {
				open = append(open, k)
			}
		}
		sort.Strings(open)
		b.WriteString("\x00open\x00" + strings.Join(open, "\x00"))
		return b.String()
	}, func(string) {
		snap := br.snap()
		// 当前文件:预览覆盖态优先,否则选中页签。
		var cur *workbenchFileSnap
		if snap.WorkbenchPreview != nil {
			cur = snap.WorkbenchPreview
		} else {
			for i := range snap.Workbench {
				if snap.Workbench[i].Name == snap.WorkbenchFile {
					cur = &snap.Workbench[i]
				}
			}
			if cur == nil && len(snap.Workbench) > 0 {
				cur = &snap.Workbench[0]
			}
		}
		ui.Column().Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
			s.Justify(s.Start),
		).Children(func() {
			// 头部
			ui.Row().Style(
				s.Align(s.Center), s.Gap(spaceMD), s.NoShrink(true),
				s.Padding(style.Pad(spaceXL, space2XL, spaceLG, space2XL)),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					return s.Background(t.BgContainerSecondary)
				}),
			).Children(func() {
				ui.Text("任务工作台").Style(
					s.FontSize(14), s.FontWeight(s.Weight(600)),
					s.Grow(1), s.MinWidth(0), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				rkit.ButtonEx(tk, "打开目录 ↗", "打开工作台目录",
					rkit.BtnOutline, snap.WorkbenchDir == "", func() {
						u.openOutputFile(br.hostCtx, outputFileSnap{
							Name:   filepath.Base(snap.WorkbenchDir),
							Path:   snap.WorkbenchDir,
							Exists: true, IsDir: true,
						}, false)
					})
				rkit.Button(tk, "关闭", rkit.BtnOutline, func() {
					u.workbenchOpen = false
					u.workbenchPreview = ""
					// 检查器产出页签托管时关闭即收起检查器。
					if u.inspectorOutputOpen() {
						u.inspectorOpen = false
					}
					br.inv()
				})
			})
			rkit.Divider(tk)
			// 路径行:显示尾段(全路径进 tooltip),不被截断藏尾。
			if snap.WorkbenchDir != "" {
				pathEl := ui.Text(workbenchDirDisplay(snap.WorkbenchDir)).Style(
					s.FontSize(fontCaption), s.SingleLine(true),
					s.MinWidth(0), s.NoShrink(true),
					s.Padding(style.Pad(spaceMD, space2XL)),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
				pathEl.Tooltip(snap.WorkbenchDir)
				rkit.Divider(tk)
			}
			// 页签行:四文件+预览文件,选中下划线单靛蓝,
			// 有实质内容点标记,缺失置灰。
			ui.Row().Style(
				s.Gap(spaceLG), s.Align(s.Center), s.NoShrink(true),
				s.Padding(style.Pad(0, space2XL)),
			).Children(func() {
				for _, f := range snap.Workbench {
					name := f.Name
					selected := snap.WorkbenchPreview == nil &&
						name == snap.WorkbenchFile
					br.workbenchTabRetained(u, tk,
						workbenchTabLabel(name), name, f.HasContent,
						!f.Exists, selected, func() {
							u.workbenchFile = name
							u.workbenchPreview = ""
							br.inv()
						})
				}
				if snap.WorkbenchPreview != nil {
					br.workbenchTabRetained(u, tk,
						snap.WorkbenchPreview.Name,
						snap.WorkbenchPreview.Path, false,
						!snap.WorkbenchPreview.Exists, true,
						func() {})
				}
			})
			rkit.Divider(tk)
			// 工具行:渲染/原文切换 + 复制/打开文件
			ui.Row().Style(
				s.Align(s.Center), s.Gap(spaceMD), s.NoShrink(true),
				s.Padding(style.Pad(spaceLG, space2XL)),
			).Children(func() {
				br.workbenchSegRetained(u, tk, snap.WorkbenchRaw)
				ui.Box().Style(s.Grow(1))
				rkit.ButtonEx(tk, "复制", "复制文件内容",
					rkit.BtnOutline, cur == nil || !cur.Exists, func() {
						if cur != nil && br.hostCtx != nil {
							br.hostCtx.WriteClipboard(cur.Content)
						}
					})
				rkit.ButtonEx(tk, "打开文件 ↗", "用系统默认应用打开文件",
					rkit.BtnOutline, cur == nil || !cur.Exists, func() {
						if cur != nil {
							u.openOutputFile(br.hostCtx, outputFileSnap{
								Name: cur.Name, Path: cur.Path,
								Exists: cur.Exists,
							}, false)
						}
					})
			})
			rkit.Divider(tk)
			// 正文滚动区
			ui.ScrollView().Style(
				s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
			).Children(func() {
				ui.Column().Style(
					s.Width(s.Fill), s.Justify(s.Start),
					s.Padding(style.Pad(space2XL)),
				).Children(func() {
					br.workbenchContentRetained(u, tk, snap, cur)
				})
			})
			rkit.Divider(tk)
			// 底部元信息:名·大小·只读 | 更新于
			ui.Row().Style(
				s.Align(s.Center), s.Gap(spaceMD), s.NoShrink(true),
				s.Padding(style.Pad(spaceLG, space2XL)),
			).Children(func() {
				meta := "只读"
				updated := ""
				if cur != nil {
					meta = cur.Name
					if cur.Exists {
						meta += " · " + fileSizeLabel(cur.Size)
					} else {
						meta += " · 已不存在"
					}
					meta += " · 只读"
					if !cur.ModTime.IsZero() {
						updated = "更新于 " +
							fileModLabel(cur.ModTime, time.Now())
					}
				}
				ui.Text(meta).Style(
					s.FontSize(fontCaption), s.SingleLine(true),
					s.Grow(1), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
				if updated != "" {
					ui.Text(updated).Style(
						s.FontSize(fontCaption), s.SingleLine(true),
						s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
				}
			})
		})
	})
}

// workbenchTabRetained 是一枚页签:中文名+有内容点+选中
// 下划线,文件名进 tooltip。
func (br *chatShellBridge) workbenchTabRetained(u *UI,
	tk *ui.Signal[*theme.Tokens], label, tooltip string, dot,
	missing, selected bool, onClick func()) {
	tab := ui.ButtonBase().Label("工作台页签 "+label).
		OnClick(onClick).Style(
		s.MinHeight(32), s.PaddingX(spaceSM), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center),
		s.Gap(spaceSM), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			fg := t.TextSecondary
			if selected {
				fg = t.Text
			}
			if missing {
				fg = t.TextQuaternary
			}
			attrs := []s.Attr{s.TextColor(fg)}
			if selected {
				attrs = append(attrs,
					s.BorderWidth(style.Pad(0, 0, 2, 0)),
					s.BorderColor(t.Primary),
					s.BorderStyle(s.Solid))
			}
			return s.Of(attrs...)
		}),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(13), s.SingleLine(true),
			s.Dynamic(func() s.Attr {
				if selected {
					return s.FontWeight(s.Weight(600))
				}
				return s.Attr{}
			}))
		if dot {
			ui.Box().Style(s.Width(5), s.Height(5), s.Radius(3),
				s.NoShrink(true),
				rkit.Bg(tk, func(t *theme.Tokens) s.Color {
					return t.Primary
				}))
		}
	})
	if tooltip != "" {
		tab.Tooltip(tooltip)
	}
}

// workbenchSegRetained 是渲染/原文分段切换(默认渲染)。
func (br *chatShellBridge) workbenchSegRetained(u *UI,
	tk *ui.Signal[*theme.Tokens], raw bool) {
	ui.Row().Style(
		s.NoShrink(true), s.Radius(6),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.BorderWidth(style.Pad(1)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		for _, seg := range []struct {
			label string
			raw   bool
		}{{"渲染", false}, {"原文", true}} {
			seg := seg
			selected := raw == seg.raw
			ui.ButtonBase().Label("工作台"+seg.label+"视图").
				OnClick(func() {
					u.workbenchRaw = seg.raw
					br.inv()
				}).Style(
				s.MinHeight(24), s.PaddingX(spaceLG), s.Radius(5),
				s.NoShrink(true), s.Direction(s.Horizontal),
				s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					if selected {
						return s.Of(
							s.Background(design.SelectedSurface(t)),
							s.TextColor(t.PrimaryText))
					}
					return s.TextColor(t.TextSecondary)
				}),
			).Children(func() {
				ui.Text(seg.label).Style(s.FontSize(fontCaption),
					s.SingleLine(true))
			})
		}
	})
}

// workbenchContentRetained 画当前文件正文:Markdown 文件默认
// 渲染(渲染前剥 HTML 注释,种子/宿主标记不摊原文;plan.md
// 走契约+计划进度结构化行式,见 workbench_plan.go),原文
// 切换看源码;非 Markdown 文本恒原文;缺失/空明示。
func (br *chatShellBridge) workbenchContentRetained(u *UI,
	tk *ui.Signal[*theme.Tokens], snap *chatShellSnapshot,
	cur *workbenchFileSnap) {
	if cur == nil {
		ui.Text("（暂无工作台文件）").Style(s.FontSize(13),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextTertiary
			}))
		return
	}
	if !cur.Exists {
		ui.Text("（文件不存在：工作台目录在，但这个文件还没生成或已被删）").Style(
			s.FontSize(13), s.LineHeight(1.5),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextTertiary
			}))
		return
	}
	if strings.TrimSpace(cur.Content) == "" {
		ui.Text("（空文件）").Style(s.FontSize(13),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextTertiary
			}))
		return
	}
	ext := fileExtOf(cur.Name)
	if !snap.WorkbenchRaw && (ext == "md" || ext == "markdown") {
		stripped := stripHTMLComments(cur.Content)
		if strings.TrimSpace(stripped) == "" {
			ui.Text("（暂无内容）").Style(s.FontSize(13),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
			return
		}
		if cur.Name == "plan.md" {
			if doc := parseWorkbenchPlan(stripped); doc.Structured {
				br.workbenchPlanRetained(u, tk, snap, doc)
				return
			}
		}
		markdownRetained(tk, stripped,
			markdownProps{Variant: markdownChat})
		return
	}
	ui.Text(cur.Content).Style(
		s.FontSize(12.5), s.LineHeight(1.55),
		rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
}
