package ui

// 对话骨架真保留式:欢迎空态、标题栏下发丝线、状态条、
// 消息区+输入区布局、任务/回顾浮卡、回到底部浮钮。标题
// 栏/消息流/输入区各自的 retained 视图直接挂进本骨架;
// 宿主帧只折算各桥快照并挂本骨架一处。原检查器抽屉整删:
// 子代理归任务列表/弹窗,轮次详情/产出/能力归单层弹窗
// (见 session_panels.go);任务/回顾是对话区右上(窄窗
// 左上)浮卡默认收缩条。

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
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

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
	HasSession  bool
	SidebarOpen bool
	CreateLabel string
	ScrollAway  bool
	// Workbench* 是产出弹窗工作台段快照(四文件/预览)。
	WorkbenchOpen bool
	WorkbenchDir  string
	WorkbenchFile string
	WorkbenchRaw  bool
	Workbench     []workbenchFileSnap
	// WorkbenchStepOpen 是 plan 步骤证据展开态(键 目录+步),
	// prepare 时克隆下发,等值跳过不被原地改 map 骗过。
	WorkbenchStepOpen map[string]bool
	// WorkbenchPreview 是「在工作台中预览」的非四文件覆盖态。
	WorkbenchPreview *workbenchFileSnap
	// Narrow 是窄窗(≤760)口径,工作台工具行收短据此。
	Narrow bool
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
	u.winWidth = winW
	snap := &chatShellSnapshot{
		SidebarOpen: u.sidebarOpen,
		CreateLabel: u.createButtonLabel(),
		ScrollAway:  u.scrollAway,
		Narrow:      winW > 0 && winW <= 760,
	}
	if sess := u.App.Current(); sess != nil {
		snap.HasSession = true
		snap.StatusBar = u.statusBarSnapshotOf(sess, time.Now())
		// 状态条实时兜底:执行中排 1 秒定时帧拾取已用时与
		// 完成态——流式/完成事件不保证触发宿主帧,无兜底
		// 对话已完成状态条仍冻在「执行中·不到1秒」。
		// statusTickAt 防重复链,非执行中清零停链。
		if snap.StatusBar != nil && snap.StatusBar.Running {
			now := c.Now()
			if u.statusTickAt.IsZero() || !now.Before(u.statusTickAt) {
				u.statusTickAt = now.Add(bgLiveInterval)
				c.After(bgLiveInterval)
			}
		} else {
			u.statusTickAt = time.Time{}
		}
		hasWB := u.App.HasTaskWorkbench(sess.BotID, sess.ID)
		// 工作台快照:产出弹窗打开时折算(工作台段与产出
		// 文件清单同弹窗)。
		if u.outputsUp &&
			(hasWB || u.workbenchPreview != "") {
			dir := u.App.TaskWorkbenchDir(sess.BotID, sess.ID)
			snap.WorkbenchOpen = true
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
	ui.Row().Style(
		s.Grow(1), s.MinHeight(0), s.MinWidth(0),
		s.Position(s.Relative), s.Justify(s.Start),
		s.Align(s.Stretch),
	).Children(func() {
		ui.Column().Style(
			s.Grow(1), s.MinHeight(0), s.MinWidth(0),
			s.Position(s.Relative), s.Justify(s.Start),
		).Children(func() {
			u.chatHeaderBridge().view(u)
			rkit.Divider(tk)
			ui.Column().Style(
				s.Grow(1), s.MinHeight(0), s.MinWidth(0),
				s.Position(s.Relative), s.Justify(s.Start),
			).Children(func() {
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
				})
				u.composerBridge().view(u)
			})
			// 状态条悬浮在正文顶部(UED 批4):显隐不再进
			// 布局挤压正文、阅读位置不跳;浮卡偏移仍按
			// StatusBarOn 下移一档避让(见 status_cards.go)。
			br.statusBarRetained(u, tk)
			// 任务/回顾浮卡:对话区右上(窄窗左上)默认收缩
			// 条,不占 header(见 status_cards.go)。
			u.statusCardsBridge().floatView(u)
		})
	})
}

// statusBarRetained 是头部下状态条(信息架构批1,UED 批4
// 改悬浮):执行中或最新轮异常时在正文顶部悬浮 32px 一行
// (状态点+活动/异常+停止本轮或查看异常),显隐不挤压正文、
// 不顶动阅读位置;空闲不出现。活动/已用时/停止只在此承载;
// 对话内状态行批3 收为一行详情入口,不重复抢位。查看
// 异常直达轮次详情弹窗异常轮。
func (br *chatShellBridge) statusBarRetained(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	// 文本/色调/按钮走绑定不整条重建:DynamicOn key 若用
	// Peek 读快照则不跟踪、活动与用时冻住;若 key 含文本
	// 则逐秒重建吞「停止本轮」点击。Show 只管有无。
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && v.StatusBar != nil
	}, func() {
		ui.Row().Style(
			s.Position(s.Absolute), s.Top(chatHeaderHeight+1),
			s.Left(0), s.Right(0), s.ZIndex(5),
			s.Height(statusBarHeight), s.NoShrink(true),
			s.Align(s.Center),
			s.Gap(spaceMD),
			s.Padding(style.Pad(0, space2XL)),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				// 执行中中性灰底+靛蓝点;暖黄只留待核对,
				// 红只留异常,不再整行暖黄误读为警告。
				bg := t.BgContainerSecondary
				if v := br.Snap.Get(); v != nil && v.StatusBar != nil {
					switch {
					case v.StatusBar.Tone >= 2:
						bg = t.ErrorBg
					case v.StatusBar.Tone == 1:
						bg = t.WarningBg
					}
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
					if v := br.Snap.Get(); v != nil && v.StatusBar != nil {
						switch {
						case v.StatusBar.Tone >= 2:
							return s.Background(t.Error)
						case v.StatusBar.Tone == 1:
							return s.Background(t.Warning)
						}
					}
					return s.Background(t.Primary)
				}))
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil &&
					v.StatusBar != nil {
					return v.StatusBar.Text
				}
				return ""
			}).Style(s.FontSize(12),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.Text
				}))
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.StatusBar != nil &&
					v.StatusBar.Running
			}, func() {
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
			})
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.StatusBar != nil &&
					!v.StatusBar.Running
			}, func() {
				plainTextButtonRetained(tk, "查看异常 ›", func() {
					if sess := u.App.Current(); sess != nil {
						u.openAnomalyDetail(sess)
					}
					br.inv()
				})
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
		rkit.FocusRing(ui.ButtonBase()).Label("回到底部").Tooltip("回到底部").OnClick(func() {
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
					s.Hover(s.Background(t.FillTertiary)))
			}),
		).Children(func() {
			ui.Icon(lucide.ChevronDown()).Style(
				s.Width(15), s.Height(15), s.NoShrink(true))
		})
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

// workbenchBodyRetained 是产出弹窗工作台段本体:打开目录
// 保留在路径行。路径行、四文件页签
// (有内容点标记)+预览页签、渲染/原文切换+复制/打开文件/定位、
// 正文(Markdown 渲染复用 markdownRetained,deliverable 默认
// 渲染)、底部文件元信息。不自带滚动:与产出文件清单共用
// 产出弹窗单滚动列。只读不编辑。
func (br *chatShellBridge) workbenchBodyRetained(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		var b strings.Builder
		b.WriteString(v.WorkbenchDir + "\x00" + v.WorkbenchFile +
			"\x00" + strconv.FormatBool(v.WorkbenchRaw) +
			"\x00" + strconv.FormatBool(
			v.Narrow))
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
			s.Width(s.Fill), s.Justify(s.Start), s.Gap(spaceMD),
		).Children(func() {
			// 路径行:显示尾段(全路径进 tooltip)+打开目录,
			// 不被截断藏尾。
			if snap.WorkbenchDir != "" {
				ui.Row().Style(s.Align(s.Center), s.Gap(spaceMD),
					s.Width(s.Fill)).Children(func() {
					pathEl := ui.Text(workbenchDirDisplay(snap.WorkbenchDir)).Style(
						s.FontSize(fontCaption), s.SingleLine(true),
						s.MinWidth(0), s.Grow(1),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
					pathEl.Tooltip(snap.WorkbenchDir)
					rkit.ButtonEx(tk, "打开目录 ↗", "打开工作台目录",
						rkit.BtnOutline, false, func() {
							u.openOutputFile(br.hostCtx, outputFileSnap{
								Name:   filepath.Base(snap.WorkbenchDir),
								Path:   snap.WorkbenchDir,
								Exists: true, IsDir: true,
							}, false)
						})
				})
			}
			// 页签行:四文件+预览文件,选中下划线单靛蓝,
			// 有实质内容点标记,缺失置灰;预览态可关闭预览
			// 回四文件(无工作台时这是唯一退出预览的路)。
			// 页签语义(UI v2 批3):RoleTabList/RoleTab+
			// AccessSelected,左右/Home/End 移焦点并同步选中
			// (预览页签在末位,方向键落到它只移焦点不改选)。
			pickFile := func(i int) {
				if i < 0 || i >= len(snap.Workbench) {
					return
				}
				u.workbenchFile = snap.Workbench[i].Name
				u.workbenchPreview = ""
				br.inv()
			}
			tabCount := len(snap.Workbench)
			if snap.WorkbenchPreview != nil {
				tabCount++
			}
			ui.Row().Label("工作台页签").Role(ui.RoleTabList).
				FocusGroup(ui.Horizontal).Style(
				s.Gap(spaceLG), s.Align(s.Center), s.NoShrink(true),
				s.Width(s.Fill),
			).Children(func() {
				for i, f := range snap.Workbench {
					i, name := i, f.Name
					selected := snap.WorkbenchPreview == nil &&
						name == snap.WorkbenchFile
					br.workbenchTabRetained(u, tk,
						workbenchTabLabel(name), name, f.HasContent,
						!f.Exists, selected, i, tabCount, pickFile,
						func() { pickFile(i) })
				}
				if snap.WorkbenchPreview != nil {
					br.workbenchTabRetained(u, tk,
						snap.WorkbenchPreview.Name,
						snap.WorkbenchPreview.Path, false,
						!snap.WorkbenchPreview.Exists, true,
						len(snap.Workbench), tabCount, pickFile,
						func() {})
					ui.Box().Style(s.Grow(1))
					plainTextButtonRetained(tk, "关闭预览", func() {
						u.workbenchPreview = ""
						br.inv()
					})
				}
			})
			rkit.Divider(tk)
			// 工具行:渲染/原文切换 + 复制/打开文件/定位
			// 窄窗打开文件收短为打开,三动作不丢。
			// 文件不存在时三者禁用(复制无内容可复制),不假装。
			narrowWB := snap.Narrow
			openLabel := "打开文件"
			if narrowWB {
				openLabel = "打开"
			}
			ui.Row().Style(
				s.Align(s.Center), s.Gap(spaceMD), s.NoShrink(true),
				s.Width(s.Fill),
			).Children(func() {
				br.workbenchSegRetained(u, tk, snap.WorkbenchRaw)
				ui.Box().Style(s.Grow(1))
				rkit.ButtonEx(tk, "复制", "复制文件内容",
					rkit.BtnOutline, cur == nil || !cur.Exists, func() {
						if cur != nil && br.hostCtx != nil {
							br.hostCtx.WriteClipboard(cur.Content)
						}
					})
				rkit.ButtonEx(tk, openLabel, "用系统默认应用打开文件",
					rkit.BtnOutline, cur == nil || !cur.Exists, func() {
						if cur != nil {
							u.openOutputFile(br.hostCtx, outputFileSnap{
								Name: cur.Name, Path: cur.Path,
								Exists: cur.Exists,
							}, false)
						}
					})
				rkit.ButtonEx(tk, "定位", "在文件夹中显示文件",
					rkit.BtnOutline, cur == nil || !cur.Exists, func() {
						if cur != nil {
							u.openOutputFile(br.hostCtx, outputFileSnap{
								Name: cur.Name, Path: cur.Path,
								Exists: cur.Exists,
							}, true)
						}
					})
			})
			// 正文:随产出弹窗整列滚动,不嵌套滚动区。
			ui.Column().Style(
				s.Width(s.Fill), s.Justify(s.Start),
			).Children(func() {
				br.workbenchContentRetained(u, tk, snap, cur)
			})
			rkit.Divider(tk)
			// 底部元信息:名·大小·只读 | 更新于
			ui.Row().Style(
				s.Align(s.Center), s.Gap(spaceMD), s.NoShrink(true),
				s.Width(s.Fill),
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
// 下划线,文件名进 tooltip。语义 RoleTab+AccessSelected/
// Checked,有内容/不存在进无障碍名文字等价;方向键经
// TabIndexPick 同步选中(焦点移动归行 FocusGroup)。
func (br *chatShellBridge) workbenchTabRetained(u *UI,
	tk *ui.Signal[*theme.Tokens], label, tooltip string, dot,
	missing, selected bool, index, count int,
	pickIndex func(int), onClick func()) {
	aria := "工作台页签 " + label
	if dot {
		aria += "（有内容）"
	}
	if missing {
		aria += "（文件不存在）"
	}
	tab := rkit.FocusRing(ui.ButtonBase().Label(aria).Role(ui.RoleTab).
		AccessSelected(selected).Checked(selected).
		OnClick(onClick))
	tab.OnKey(func(ev ui.KeyEvent) bool {
		rkit.TabIndexPick(ev, count, index, pickIndex)
		return false
	})
	tab.Style(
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

// workbenchSegRetained 是渲染/原文分段切换(默认渲染):
// radiogroup 语义,左右/Home/End 移焦点并同步选中。
func (br *chatShellBridge) workbenchSegRetained(u *UI,
	tk *ui.Signal[*theme.Tokens], raw bool) {
	ui.Row().Label("工作台视图").Role(ui.RoleRadioGroup).
		FocusGroup(ui.Horizontal).Style(
		s.NoShrink(true), s.Radius(6),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.BorderWidth(style.Pad(1)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		segs := []struct {
			label string
			raw   bool
		}{{"渲染", false}, {"原文", true}}
		for i, seg := range segs {
			i, seg := i, seg
			selected := raw == seg.raw
			el := rkit.FocusRing(ui.ButtonBase().
				Label("工作台" + seg.label + "视图").Role(ui.RoleRadio).
				Checked(selected).
				OnClick(func() {
					u.workbenchRaw = seg.raw
					br.inv()
				}))
			el.OnKey(func(ev ui.KeyEvent) bool {
				rkit.TabIndexPick(ev, len(segs), i, func(to int) {
					u.workbenchRaw = segs[to].raw
					br.inv()
				})
				return false
			})
			el.Style(
				s.MinHeight(28), s.PaddingX(spaceLG), s.Radius(5),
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
		s.FontSize(13), s.LineHeight(1.55),
		rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
}
