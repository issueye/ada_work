package main

import (
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans" // mygo 自带字符串中文目录,缺了编辑菜单回退英文
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// GUI:无原生 header——Windows Frameless + 自绘三键,非 Windows
// 隐藏标题栏保留系统键;一条 40px 自绘顶栏(A 标+页签+状态+
// 三键,空白区拖拽/双击最大化),流水线以五步步骤条+总进度
// 展示。mygo retained API:元素建一次,状态全走 signal,流水线
// goroutine 经 Window.Update 回主线程写 signal。弹窗深度 0。
// 页:流水线(步骤条+选项+日志一行展开)/产物/关于。窄窗顶栏
// 只留 A 标+页签+状态点+三键,步骤条五节点不挤叠。

type guiState struct {
	win *mygo.Window
	nav *ui.Signal[string] // pipeline / artifacts / about
	// 仓库根/版本/产物目录(文本框直绑)。
	root    *ui.Signal[string]
	version *ui.Signal[string]
	outDir  *ui.Signal[string]
	// 平台胶囊单选:goos/goarch 成对。
	platform *ui.Signal[string]
	// 目标胶囊多选。
	desktop  *ui.Signal[bool]
	runtimeT *ui.Signal[bool]
	relay    *ui.Signal[bool]
	server   *ui.Signal[bool]
	mobile   *ui.Signal[bool]
	// 流水线开关胶囊。
	pull     *ui.Signal[bool]
	update   *ui.Signal[bool]
	clean    *ui.Signal[bool]
	vet      *ui.Signal[bool]
	test     *ui.Signal[bool]
	zip      *ui.Signal[bool]
	building *ui.Signal[bool]
	status   *ui.Signal[string]
	stages   *ui.Signal[map[StageID]StageEvent]
	logText  *ui.Signal[string]
	logOpen  *ui.Signal[bool]
	artsText *ui.Signal[string]
	// maximized 供自绘三键在最大化/还原间切换,由窗口事件维护。
	maximized *ui.Signal[bool]
	// customControls:Windows Frameless 自绘三键;无头截图置 true
	// 预览 Windows 形态。非 Windows 系统键保留,不自绘。
	customControls bool
}

var platforms = []struct{ id, label, goos, goarch string }{
	{"windows/amd64", "Windows x64", "windows", "amd64"},
	{"windows/arm64", "Windows ARM", "windows", "arm64"},
	{"linux/amd64", "Linux x64", "linux", "amd64"},
	{"linux/arm64", "Linux ARM", "linux", "arm64"},
	{"darwin/arm64", "macOS ARM", "darwin", "arm64"},
	{"darwin/amd64", "macOS x64", "darwin", "amd64"},
}

func newGUIState() *guiState {
	stages := map[StageID]StageEvent{}
	for _, id := range stageOrder {
		stages[id] = StageEvent{ID: id, State: StagePending}
	}
	g := &guiState{
		nav:            ui.NewSignal("pipeline"),
		root:           ui.NewSignal(""),
		version:        ui.NewSignal(""),
		outDir:         ui.NewSignal(""),
		platform:       ui.NewSignal(runtime.GOOS + "/" + runtime.GOARCH),
		desktop:        ui.NewSignal(true),
		runtimeT:       ui.NewSignal(false),
		relay:          ui.NewSignal(false),
		server:         ui.NewSignal(false),
		mobile:         ui.NewSignal(false),
		pull:           ui.NewSignal(true),
		update:         ui.NewSignal(true),
		clean:          ui.NewSignal(false),
		vet:            ui.NewSignal(false),
		test:           ui.NewSignal(false),
		zip:            ui.NewSignal(true),
		building:       ui.NewSignal(false),
		status:         ui.NewSignal("就绪"),
		stages:         ui.NewSignalFunc(stages, nil),
		logText:        ui.NewSignal(""),
		logOpen:        ui.NewSignal(false),
		artsText:       ui.NewSignal(""),
		maximized:      ui.NewSignal(false),
		customControls: runtime.GOOS == "windows",
	}
	root := ""
	if wd, err := os.Getwd(); err == nil {
		if r, err := DetectRoot(wd); err == nil {
			root = r
		}
	}
	if root == "" {
		if exe, err := os.Executable(); err == nil {
			if r, err := DetectRoot(filepath.Dir(exe)); err == nil {
				root = r
			}
		}
	}
	if root != "" {
		g.root.Set(root)
		if v, err := resolveVersion(root, ""); err == nil {
			g.version.Set(v)
		}
		g.outDir.Set(filepath.Join(root, "dist", "ada-pack"))
	}
	return g
}

// post 把 signal 写入送回主线程;无窗口(无头截图)时直接执行。
func (g *guiState) post(fn func()) {
	if g.win != nil {
		g.win.Update(fn)
	} else {
		fn()
	}
}

func (g *guiState) goosArch() (string, string) {
	for _, p := range platforms {
		if p.id == g.platform.Peek() {
			return p.goos, p.goarch
		}
	}
	return runtime.GOOS, runtime.GOARCH
}

func (g *guiState) targets() []string {
	var ts []string
	if g.desktop.Peek() {
		ts = append(ts, "desktop")
	}
	if g.runtimeT.Peek() {
		ts = append(ts, "runtime")
	}
	if g.relay.Peek() {
		ts = append(ts, "relay")
	}
	if g.server.Peek() {
		ts = append(ts, "server")
	}
	if g.mobile.Peek() {
		ts = append(ts, "mobile")
	}
	return ts
}

func (g *guiState) appendLog(line string) {
	g.post(func() {
		text := g.logText.Peek() + line + "\n"
		if len(text) > 200_000 {
			text = text[len(text)-150_000:]
		}
		g.logText.Set(text)
	})
}

func (g *guiState) onStage(ev StageEvent) {
	g.post(func() {
		stages := make(map[StageID]StageEvent, len(g.stages.Peek()))
		for k, v := range g.stages.Peek() {
			stages[k] = v
		}
		stages[ev.ID] = ev
		g.stages.Set(stages)
		if ev.State == StageRunning {
			g.status.Set(ev.ID.Label() + "中…")
		}
	})
}

func (g *guiState) startBuild() {
	if g.building.Peek() {
		return
	}
	g.building.Set(true)
	g.status.Set("流水线运行中…")
	g.logText.Set("")
	g.artsText.Set("")
	stages := map[StageID]StageEvent{}
	for _, id := range stageOrder {
		stages[id] = StageEvent{ID: id, State: StagePending}
	}
	g.stages.Set(stages)
	goos, goarch := g.goosArch()
	cfg := Config{
		Root: g.root.Peek(), Targets: g.targets(), GOOS: goos, GOARCH: goarch,
		Version: g.version.Peek(), Clean: g.clean.Peek(), Vet: g.vet.Peek(),
		Test: g.test.Peek(), Zip: g.zip.Peek(), Strip: true,
		Pull: g.pull.Peek(), Update: g.update.Peek(),
		OnStage: g.onStage,
	}
	go func() {
		res, err := Build(cfg, g.appendLog)
		g.post(func() {
			g.building.Set(false)
			if err != nil {
				g.status.Set("失败: " + err.Error())
				return
			}
			g.status.Set(fmt.Sprintf("完成 v%s %s", res.Version, res.Commit))
			g.outDir.Set(res.OutDir)
			var sb strings.Builder
			for _, a := range res.Artifacts {
				fmt.Fprintf(&sb, "%s  %.2f MB\n  sha256 %s…  版本 %s 提交 %s\n",
					a.Name, float64(a.Size)/1e6, a.SHA256[:16], orDash(a.Version), orDash(a.Commit))
			}
			if len(res.Plugins) > 0 {
				fmt.Fprintf(&sb, "plugins/ %d 个: %s\n", len(res.Plugins), strings.Join(res.Plugins, ", "))
			}
			if res.ZipPath != "" {
				sb.WriteString("zip: " + res.ZipPath + "\n")
			}
			g.artsText.Set(sb.String())
		})
	}()
}

func (g *guiState) openOutDir() {
	dir := g.outDir.Peek()
	if dir == "" && g.root.Peek() != "" {
		dir = filepath.Join(g.root.Peek(), "dist", "ada-pack")
	}
	_ = os.MkdirAll(dir, 0o755)
	switch runtime.GOOS {
	case "windows":
		_ = exec.Command("explorer", dir).Start()
	case "darwin":
		_ = exec.Command("open", dir).Start()
	default:
		_ = exec.Command("xdg-open", dir).Start()
	}
}

// PagePack 风格 token:浅灰底、白卡、发丝边、中性灰阶、单强调。
var (
	colBg       = s.RGB(245, 245, 246) // 主区浅灰
	colCard     = s.RGB(255, 255, 255)
	colBorder   = s.RGB(228, 228, 231)
	colText     = s.RGB(27, 27, 30)
	colMuted    = s.RGB(98, 98, 106)
	colFaint    = s.RGB(155, 155, 162)
	colSelected = s.RGB(233, 233, 237) // 侧栏选中一档灰
	colAccent   = s.RGB(94, 106, 210)  // 只绑运行状态小信号
	colOK       = s.RGB(46, 125, 90)
	colFail     = s.RGB(192, 57, 43)
	colCapsule  = s.RGB(27, 27, 30) // 胶囊选中:深底白字(PagePack 口径)
)

func (g *guiState) view() {
	size := ui.Current().Size()
	narrow := func() bool {
		w := size.Get().Width
		return w > 0 && w < 900
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill),
		s.Background(colBg)).Children(func() {
		g.topBar(narrow)
		ui.Box().Style(s.Height(1), s.Shrink(0), s.Background(colBorder))
		ui.ScrollView().Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Gap(12), s.Padding(16), s.Width(s.Fill)).Children(func() {
				ui.Dynamic(func() {
					switch g.nav.Get() {
					case "artifacts":
						g.artifactsPage()
					case "about":
						g.aboutPage()
					default:
						g.pipelinePage(narrow)
					}
				})
			})
		})
	})
}

// topBar 40px 自绘顶栏:A 标 + Ada Pack + 版本·提交 + 页签 +
// 状态 + (Windows)三键。整条 DragWindow,空白区拖拽、双击
// 最大化;页签/三键是子按钮,点击不触发拖拽。非 Windows 隐藏
// 标题栏时按 TitleBar 读数给系统键留位。
func (g *guiState) topBar(narrow func() bool) {
	bar := ui.Current().TitleBar()
	ui.Row().DragWindow().Style(
		s.Height(40), s.Gap(10), s.Align(s.Center), s.Shrink(0),
		s.Dynamic(func() s.Attr {
			b := bar.Get()
			left, right := float32(12), float32(8)
			if b.Left > 0 {
				left = b.Left + 8
			}
			if b.Right > 0 {
				right = b.Right + 8
			}
			if g.customControls {
				right = 4
			}
			return s.Padding(0, right, 0, left)
		}),
	).Children(func() {
		ui.Box().Style(s.Size(20, 20), s.Radius(5), s.Shrink(0),
			s.Background(colCapsule), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text("A").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(colCard))
		})
		ui.Show(func() bool { return !narrow() }, func() {
			ui.Text("Ada Pack").Style(s.FontSize(13), s.FontWeight(s.Semibold),
				s.TextColor(colText), s.SingleLine(true), s.Shrink(0))
			ui.Text(func() string {
				v := Version
				if v == "" {
					v = g.version.Get()
				}
				if v == "" {
					return ""
				}
				if v != "dev" {
					v = "v" + v
				}
				if Commit != "" {
					return v + " · " + Commit
				}
				return v
			}).Style(s.FontSize(11), s.TextColor(colFaint), s.SingleLine(true), s.Shrink(0))
		})
		tab := func(id, label string) {
			selected := func() bool { return g.nav.Get() == id }
			ui.ButtonBase().Label(label).
				Style(s.MinHeight(26), s.PaddingX(10), s.Radius(6), s.Shrink(0),
					s.Cursor(s.CursorPointer), s.Justify(s.Center),
					s.Hover(s.Background(colSelected)),
					s.When(selected, s.Background(colSelected))).
				OnClick(func() { g.nav.Set(id) }).
				Children(func() {
					ui.Text(label).Style(s.FontSize(13), s.SingleLine(true),
						s.TextColor(colMuted),
						s.When(selected, s.TextColor(colText), s.FontWeight(s.Semibold)))
				})
		}
		tab("pipeline", "流水线")
		tab("artifacts", "产物")
		tab("about", "关于")
		ui.Spacer()
		// 状态:点 + 文案;窄窗只留点。
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Shrink(0)).Children(func() {
			ui.Box().Style(s.Size(8, 8), s.Radius(4), s.Shrink(0),
				s.Dynamic(func() s.Attr {
					return s.Background(g.statusColor())
				}))
			ui.Show(func() bool { return !narrow() }, func() {
				ui.Text(g.status).Style(s.FontSize(12), s.SingleLine(true),
					s.Dynamic(func() s.Attr {
						return s.TextColor(g.statusColor())
					}))
			})
		})
		if g.customControls {
			g.windowControls()
		}
	})
}

// statusColor 状态点/文案色:运行靛蓝、失败红、完成绿、其余灰。
func (g *guiState) statusColor() s.Color {
	if g.building.Get() {
		return colAccent
	}
	st := g.status.Get()
	switch {
	case strings.HasPrefix(st, "失败"):
		return colFail
	case strings.HasPrefix(st, "完成"):
		return colOK
	default:
		return colMuted
	}
}

// windowControls Frameless Windows 三键:最小化/最大化(还原)/关闭,
// 关闭悬停红底白字,只染按钮本身。
func (g *guiState) windowControls() {
	control := func(label, glyph string, isClose, maximize bool, fn func()) {
		el := ui.ButtonBase().Label(label).OnClick(fn).Style(
			s.Width(40), s.Height(28), s.Radius(6), s.Shrink(0),
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				if isClose {
					return s.Of(s.TextColor(colText),
						s.Hover(s.Background(s.Hex("#C42B1C")), s.TextColor(s.Hex("#FFFFFF"))),
						s.Pressed(s.Background(s.Hex("#C42B1C")), s.TextColor(s.Hex("#FFFFFF"))))
				}
				return s.Of(s.TextColor(colText),
					s.Hover(s.Background(colSelected)),
					s.Pressed(s.Background(colBorder)))
			}),
		)
		if maximize {
			el.MaximizeButton() // 原生贴靠布局入口
		}
		el.Children(func() {
			ui.Text(glyph).Style(s.FontSize(11), s.SingleLine(true))
		})
	}
	ui.Row().Style(s.Gap(2), s.Align(s.Center), s.Shrink(0)).Children(func() {
		control("最小化", "—", false, false, func() {
			if g.win != nil {
				g.win.Minimize()
			}
		})
		ui.Dynamic(func() {
			if g.maximized.Get() {
				control("还原", "❐", false, true, func() {
					if g.win != nil {
						g.win.Unmaximize()
					}
				})
			} else {
				control("最大化", "□", false, true, func() {
					if g.win != nil {
						g.win.Maximize()
					}
				})
			}
		})
		control("关闭", "✕", true, false, func() {
			if g.win != nil {
				g.win.Close()
			}
		})
	})
}

func card(title string, body func()) {
	ui.Column().Style(s.Gap(10), s.Padding(14), s.Radius(10),
		s.BorderWidth(1), s.BorderColor(colBorder), s.Background(colCard),
		s.Width(s.Fill)).Children(func() {
		ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(colText))
		body()
	})
}

func field(label string, value *ui.Signal[string]) {
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Text(label).Style(s.FontSize(11), s.TextColor(colMuted))
		ui.TextInput(value)
	})
}

// capsule 胶囊单选/开关:选中深底白字,未选白底发丝边灰字。
func capsule(label string, selected func() bool, onClick func()) {
	ui.ButtonBase().Label(label).
		Style(s.MinHeight(26), s.PaddingX(12), s.Radius(999),
			s.Cursor(s.CursorPointer), s.Shrink(0),
			s.Background(colCard), s.BorderWidth(1), s.BorderColor(colBorder),
			s.When(selected, s.Background(colCapsule), s.BorderColor(colCapsule))).
		OnClick(onClick).
		Children(func() {
			ui.Text(label).Style(s.FontSize(12), s.SingleLine(true),
				s.TextColor(colMuted),
				s.When(selected, s.TextColor(colCard)))
		})
}

func capsuleRow(label string, items func()) {
	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Text(label).Style(s.FontSize(11), s.TextColor(colMuted))
		ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(items)
	})
}

func stageDot(state StageState) (s.Color, string) {
	switch state {
	case StageRunning:
		return colAccent, "运行中"
	case StageOK:
		return colOK, "完成"
	case StageFailed:
		return colFail, "失败"
	case StageSkipped:
		return colFaint, "跳过"
	default:
		return colBorder, "待运行"
	}
}

// stageProgress 总进度 0..1:完成/跳过计整步,运行中计半步,
// 失败停在该步起点。纯函数,单测守口径。
func stageProgress(stages map[StageID]StageEvent) float32 {
	done := float32(0)
	for _, id := range stageOrder {
		switch stages[id].State {
		case StageOK, StageSkipped:
			done++
		case StageRunning:
			done += 0.5
		}
	}
	return done / float32(len(stageOrder))
}

func stageDefaultDetail(id StageID) string {
	return map[StageID]string{
		StagePull: "git pull --ff-only", StageUpdate: "依赖 + 插件/preset 核对",
		StageVersion: "版本/提交/五件核对", StageCompile: "五件套编译",
		StagePackage: "plugins/presets/manifest/zip",
	}[id]
}

// stepper 五步步骤条:节点(完成绿勾/运行靛蓝编号+光晕/失败红叉/
// 跳过灰勾/待运行灰圈编号)+连接线按进度填充,下方总进度条与
// 一行各步详情(窄窗只留版本与当前步)。
func (g *guiState) stepper(narrow func() bool) {
	ui.Column().Style(s.Gap(12), s.Padding(16), s.Radius(10),
		s.BorderWidth(1), s.BorderColor(colBorder), s.Background(colCard),
		s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.Align(s.Start), s.Width(s.Fill)).Children(func() {
			for i, id := range stageOrder {
				i, id := i, id
				ev := func() StageEvent { return g.stages.Get()[id] }
				last := i == len(stageOrder)-1
				colStyle := []s.Attr{s.Gap(6)}
				if last {
					colStyle = append(colStyle, s.Shrink(0))
				} else {
					colStyle = append(colStyle, s.Grow(1), s.Basis(0), s.MinWidth(0))
				}
				ui.Column().Style(colStyle...).Children(func() {
					// 节点 + 连接线
					ui.Row().Style(s.Align(s.Center), s.Width(s.Fill)).Children(func() {
						ui.Box().Style(s.Size(26, 26), s.Radius(13), s.Shrink(0),
							s.Align(s.Center), s.Justify(s.Center),
							s.Dynamic(func() s.Attr {
								switch ev().State {
								case StageOK:
									return s.Background(colOK)
								case StageFailed:
									return s.Background(colFail)
								case StageRunning:
									return s.Of(s.Background(colCard),
										s.BorderWidth(2), s.BorderColor(colAccent),
										s.Shadow(s.BoxShadow{Spread: 4, Color: s.Hex("#E3E6FA")}))
								case StageSkipped:
									return s.Background(colFaint)
								default:
									return s.Of(s.Background(colCard),
										s.BorderWidth(1), s.BorderColor(colBorder))
								}
							})).Children(func() {
							ui.Text(func() string {
								switch ev().State {
								case StageOK, StageSkipped:
									return "✓"
								case StageFailed:
									return "✕"
								default:
									return strconv.Itoa(i + 1)
								}
							}).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.SingleLine(true),
								s.Dynamic(func() s.Attr {
									switch ev().State {
									case StageOK, StageFailed, StageSkipped:
										return s.TextColor(colCard)
									case StageRunning:
										return s.TextColor(colAccent)
									default:
										return s.TextColor(colFaint)
									}
								}))
						})
						if !last {
							next := stageOrder[i+1]
							ui.Box().Style(s.Height(2), s.Grow(1), s.Basis(0), s.MinWidth(8),
								s.Dynamic(func() s.Attr {
									stages := g.stages.Get()
									switch {
									case stages[next].State == StageRunning:
										return s.Background(colAccent)
									case stages[id].State == StageOK:
										return s.Background(colOK)
									case stages[id].State == StageFailed:
										return s.Background(colFail)
									default:
										return s.Background(colBorder)
									}
								}))
						}
					})
					// 步名 + 状态
					ui.Column().Style(s.Gap(1),
						s.Dynamic(func() s.Attr {
							if last {
								return s.Align(s.End)
							}
							return s.Align(s.Start)
						})).Children(func() {
						ui.Text(id.Label()).Style(s.FontSize(13),
							s.FontWeight(s.Semibold), s.TextColor(colText), s.SingleLine(true))
						ui.Text(func() string {
							_, stateText := stageDot(ev().State)
							return stateText
						}).Style(s.FontSize(11), s.SingleLine(true),
							s.Dynamic(func() s.Attr {
								dot, _ := stageDot(ev().State)
								if ev().State == StagePending {
									dot = colFaint
								}
								return s.TextColor(dot)
							}))
					})
				})
			}
		})
		// 总进度条
		ui.Box().Style(s.Height(5), s.Radius(3), s.Background(colSelected),
			s.Width(s.Fill)).Children(func() {
			ui.Box().Style(s.Height(5), s.Radius(3),
				s.Dynamic(func() s.Attr {
					stages := g.stages.Get()
					col := colAccent
					for _, id := range stageOrder {
						if stages[id].State == StageFailed {
							col = colFail
						}
					}
					if stageProgress(stages) >= 1 {
						col = colOK
					}
					return s.Of(s.Width(s.Percent(stageProgress(stages)*100)),
						s.Background(col))
				}))
		})
		ui.Box().Style(s.Height(1), s.Background(colBorder))
		// 一行各步详情;窄窗只留版本与当前步。
		ui.Row().Style(s.Gap(16), s.Align(s.Center), s.Wrap(true)).Children(func() {
			for _, id := range stageOrder {
				id := id
				ev := func() StageEvent { return g.stages.Get()[id] }
				show := func() bool {
					if !narrow() {
						return true
					}
					return id == StageVersion || ev().State == StageRunning || ev().State == StageFailed
				}
				ui.Show(show, func() {
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Text(id.Label()).Style(s.FontSize(12),
							s.FontWeight(s.Semibold), s.SingleLine(true),
							s.Dynamic(func() s.Attr {
								if ev().State == StageRunning {
									return s.TextColor(colAccent)
								}
								return s.TextColor(colText)
							}))
						ui.Text(func() string {
							if d := ev().Detail; d != "" {
								return d
							}
							if ev().State == StageRunning {
								return stageDefaultDetail(id) + "中…"
							}
							return stageDefaultDetail(id)
						}).Style(s.FontSize(12), s.SingleLine(true),
							s.Dynamic(func() s.Attr {
								if ev().State == StageRunning {
									return s.TextColor(colAccent)
								}
								return s.TextColor(colMuted)
							}))
					})
				})
			}
		})
	})
}

func (g *guiState) pipelinePage(narrow func() bool) {
	g.stepper(narrow)
	// 选项卡:仓库根与版本宽窗并排、窄窗堆叠。
	card("选项", func() {
		ui.Dynamic(func() {
			if narrow() {
				field("仓库根(自动探测,可改)", g.root)
				ui.Box().Style(s.Width(180)).Children(func() {
					field("版本(VERSION)", g.version)
				})
				return
			}
			ui.Row().Style(s.Gap(12), s.Align(s.Start)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
					field("仓库根(自动探测,可改)", g.root)
				})
				ui.Box().Style(s.Width(200), s.Shrink(0)).Children(func() {
					field("版本(VERSION)", g.version)
				})
			})
		})
		capsuleRow("平台", func() {
			for _, p := range platforms {
				p := p
				capsule(p.label,
					func() bool { return g.platform.Get() == p.id },
					func() { g.platform.Set(p.id) })
			}
		})
		toggle := func(label string, sig *ui.Signal[bool]) {
			capsule(label,
				func() bool { return sig.Get() },
				func() { sig.Set(!sig.Peek()) })
		}
		capsuleRow("目标", func() {
			toggle("桌面五件套", g.desktop)
			toggle("运行时", g.runtimeT)
			toggle("Relay", g.relay)
			toggle("Server", g.server)
			toggle("移动端", g.mobile)
		})
		capsuleRow("流水线开关", func() {
			toggle("拉取", g.pull)
			toggle("更新", g.update)
			toggle("清理产物", g.clean)
			toggle("vet 前置", g.vet)
			toggle("test 前置", g.test)
			toggle("打 zip", g.zip)
		})
		ui.Text("桌面五件套 = ada 运行时 + ada_chat + ada_pty + computer_use + ada_index + plugins/ + presets/;拉取只 ff-only,脏工作区拒绝;移动端需 Android SDK/NDK/JDK").
			Style(s.FontSize(11), s.TextColor(colFaint))
	})
	// 运行行独立成卡。
	ui.Row().Style(s.Gap(10), s.Padding(12), s.Radius(10), s.Align(s.Center),
		s.Wrap(true), s.BorderWidth(1), s.BorderColor(colBorder),
		s.Background(colCard), s.Width(s.Fill)).Children(func() {
		ui.Button(func() string {
			if g.building.Get() {
				return "运行中…"
			}
			return "运行流水线"
		}).Disabled(g.building).OnClick(g.startBuild)
		ui.Button("打开产物目录").OnClick(g.openOutDir)
		ui.Text("产物 → dist/ada-pack/bin + plugins/ + presets/ + manifest.json").
			Style(s.FontSize(11), s.TextColor(colMuted))
	})
	// 日志一行预览,点开展开/收起。
	ui.Column().Style(s.Radius(10), s.BorderWidth(1), s.BorderColor(colBorder),
		s.Background(colCard), s.Width(s.Fill)).Children(func() {
		ui.ButtonBase().Label("日志").
			Style(s.MinHeight(36), s.PaddingX(12), s.Radius(10),
				s.Cursor(s.CursorPointer), s.Justify(s.Start), s.Width(s.Fill),
				s.Hover(s.Background(colBg))).
			OnClick(func() { g.logOpen.Set(!g.logOpen.Peek()) }).
			Children(func() {
				ui.Text(func() string {
					arrow := "›"
					if g.logOpen.Get() {
						arrow = "⌄"
					}
					return arrow + " " + g.logPreview()
				}).Style(s.FontSize(12), s.TextColor(colMuted), s.SingleLine(true),
					s.Grow(1), s.Basis(0), s.MinWidth(0))
			})
		ui.Show(func() bool { return g.logOpen.Get() }, func() {
			ui.Box().Style(s.Height(1), s.Background(colBorder))
			ui.Text(func() string {
				if t := g.logText.Get(); t != "" {
					return t
				}
				return "(尚无日志)"
			}).Style(s.FontSize(11), s.TextColor(colText), s.Padding(12))
		})
	})
}

// logPreview 日志一行预览:最后一行非空日志 + 「日志(点开展开)」。
func (g *guiState) logPreview() string {
	lines := strings.Split(strings.TrimRight(g.logText.Get(), "\n"), "\n")
	last := ""
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			last = strings.TrimSpace(lines[i])
			break
		}
	}
	if g.logOpen.Get() {
		if last == "" {
			return "日志(点收起)"
		}
		return last + " · 日志(点收起)"
	}
	if last == "" {
		return "日志(点展开)"
	}
	return last + " · 日志(点展开)"
}

func (g *guiState) artifactsPage() {
	card("产物", func() {
		ui.Text(func() string {
			if t := g.artsText.Get(); t != "" {
				return t
			}
			return "尚无本次产物。运行流水线后这里列五件套大小/SHA256/注入版本与 plugins/zip。"
		}).Style(s.FontSize(12), s.TextColor(colMuted))
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Button("打开产物目录").OnClick(g.openOutDir)
			ui.Text(g.outDir).Style(s.FontSize(11), s.TextColor(colFaint),
				s.SingleLine(true), s.Grow(1), s.Basis(0), s.MinWidth(0))
		})
	})
	card("已有五件核对", func() {
		ui.Dynamic(func() {
			root := g.root.Get()
			if root == "" {
				ui.Text("未探测到仓库根。").Style(s.FontSize(12), s.TextColor(colMuted))
				return
			}
			goos, _ := g.goosArch()
			commit := gitCommit(root)
			for _, n := range checkExistingPieces(g.outDir.Get(), goos, commit) {
				col := colMuted
				if strings.Contains(n, "旧提交") || strings.Contains(n, "缺失") {
					col = colFail
				} else if strings.Contains(n, "同批") {
					col = colOK
				}
				ui.Text("– "+n).Style(s.FontSize(12), s.TextColor(col), s.SingleLine(true))
			}
			ui.Text("与当前提交 "+orDash(commit)+" 对照;混批/旧件运行流水线即同批换新。").
				Style(s.FontSize(11), s.TextColor(colFaint))
		})
	})
}

func (g *guiState) aboutPage() {
	card("关于 Ada Pack", func() {
		ui.Text("ada_pack "+orDash(Version)+" · "+orDash(Commit)+" · "+orDash(BuildTime)).
			Style(s.FontSize(12), s.TextColor(colText))
		ui.Text("ada_work 编译打包的单一事实源:拉取 → 更新 → 版本 → 编译 → 打包一条流水线,GUI 与 CLI 同口径。").
			Style(s.FontSize(12), s.TextColor(colMuted))
		ui.Text("CLI:ada_pack pipeline --goos windows --goarch amd64 一键;ada_pack status 只读核对。").
			Style(s.FontSize(12), s.TextColor(colMuted))
		ui.Text("拉取只 git pull --ff-only,工作区脏或无上游拒绝,不 stash 不 rebase;更新只 go mod download,不改 go.mod。").
			Style(s.FontSize(12), s.TextColor(colMuted))
		ui.Text("桌面五件套必须同目录同批换新:ada 运行时里有 Go 内置插件,只换桌面会跑旧运行时。").
			Style(s.FontSize(12), s.TextColor(colMuted))
	})
}

func runGUI() {
	mygo.App.SetLocale("zh-Hans")
	g := newGUIState()
	mygo.App.WhenReady(func() {
		o := mygo.WindowOptions{
			Title:           "Ada Pack · ada_work 编译打包",
			Width:           1100,
			Height:          780,
			MinWidth:        480,
			MinHeight:       520,
			StateKey:        "ada-pack-main",
			BackgroundColor: "light-dark(#f5f5f6, #1a1b1d)",
			Content:         ui.View(g.view),
		}
		if runtime.GOOS == "windows" {
			// Frameless 去原生 header(与 ada_chat 主窗同口径),
			// 三键由顶栏自绘。
			o.Frameless = true
			o.CornerRadius = 8
		} else {
			// 隐藏标题栏保留系统键,顶栏按 TitleBar 读数留位。
			o.TitleBarStyle = mygo.TitleBarHidden
			o.TitleBarHeight = 40
		}
		g.win = mygo.NewWindow(o)
		g.win.OnMaximize(func() { g.post(func() { g.maximized.Set(true) }) })
		g.win.OnUnmaximize(func() { g.post(func() { g.maximized.Set(false) }) })
		g.win.OnRestore(func() {
			g.post(func() { g.maximized.Set(g.win.IsMaximized()) })
		})
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// cmdScreenshot 无头渲染 GUI 到 PNG,验证宽/窄布局不挤叠。
// args: [out] [w] [h] [nav]
func cmdScreenshot(args []string) int {
	out := "ada-pack.png"
	w, h := 980, 720
	if len(args) > 0 {
		out = args[0]
	}
	if len(args) > 2 {
		w, _ = strconv.Atoi(args[1])
		h, _ = strconv.Atoi(args[2])
	}
	g := newGUIState()
	g.customControls = true // 预览 Windows Frameless 三键形态
	if len(args) > 3 {
		g.nav.Set(args[3])
	}
	stages := g.stages.Peek()
	stages[StagePull] = StageEvent{ID: StagePull, State: StageOK, Detail: "c98a868 → 48662133"}
	stages[StageUpdate] = StageEvent{ID: StageUpdate, State: StageOK, Detail: "依赖 5 个模块 · 插件 13 个"}
	stages[StageVersion] = StageEvent{ID: StageVersion, State: StageOK, Detail: "v0.4.0 · 48662133"}
	stages[StageCompile] = StageEvent{ID: StageCompile, State: StageRunning}
	g.stages.Set(stages)
	g.building.Set(true)
	g.status.Set("编译中…")
	if g.root.Peek() == "" {
		g.root.Set(`E:\codes\go_projects\ada_work`)
	}
	if g.version.Peek() == "" {
		g.version.Set("0.4.0")
	}
	g.logText.Set("== 拉取 ==\n拉取后 main @ 48662133 ↑0 ↓0\n== 编译 ==\ngo build 五件套编译中\n")
	g.artsText.Set("ada.exe  38.20 MB\n  sha256 0123456789abcdef…  版本 0.4.0 提交 145b4a0\nada_chat.exe  42.10 MB\n  sha256 fedcba9876543210…  版本 0.4.0 提交 145b4a0\nplugins/ 16 个\nzip: dist/ada-pack/ada-0.4.0-windows-amd64.zip\n")
	img := ui.Render(g.view, w, h, 1)
	f, err := os.Create(out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(out)
	return 0
}
