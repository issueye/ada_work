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

// GUI:参考 PagePack 窗体风格——侧栏导航、浅灰底白卡片、胶囊
// 单选、低顶栏(38px)。mygo v1.0.0-beta.16 retained API:元素建
// 一次,状态全走 signal,流水线 goroutine 经 Window.Update 回主线程
// 写 signal。弹窗深度 0。页:流水线(五段状态+选项+日志)/产物/关于。
// 窄窗侧栏收窄、卡片单列,不挤叠。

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
	artsText *ui.Signal[string]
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
		nav:      ui.NewSignal("pipeline"),
		root:     ui.NewSignal(""),
		version:  ui.NewSignal(""),
		outDir:   ui.NewSignal(""),
		platform: ui.NewSignal(runtime.GOOS + "/" + runtime.GOARCH),
		desktop:  ui.NewSignal(true),
		runtimeT: ui.NewSignal(false),
		relay:    ui.NewSignal(false),
		server:   ui.NewSignal(false),
		mobile:   ui.NewSignal(false),
		pull:     ui.NewSignal(true),
		update:   ui.NewSignal(true),
		clean:    ui.NewSignal(false),
		vet:      ui.NewSignal(false),
		test:     ui.NewSignal(false),
		zip:      ui.NewSignal(true),
		building: ui.NewSignal(false),
		status:   ui.NewSignal("就绪"),
		stages:   ui.NewSignalFunc(stages, nil),
		logText:  ui.NewSignal(""),
		artsText: ui.NewSignal(""),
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
	colSidebar  = s.RGB(238, 238, 240)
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
		return w > 0 && w < 760
	}
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch),
		s.Background(colBg)).Children(func() {
		g.sidebar(narrow)
		ui.Box().Style(s.Width(1), s.Shrink(0), s.Background(colBorder))
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.MinHeight(0),
			s.Height(s.Fill)).Children(func() {
			g.topBar()
			ui.Box().Style(s.Height(1), s.Shrink(0), s.Background(colBorder))
			ui.ScrollView().Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Gap(12), s.Padding(12), s.Width(s.Fill)).Children(func() {
					ui.Dynamic(func() {
						switch g.nav.Get() {
						case "artifacts":
							g.artifactsPage()
						case "about":
							g.aboutPage()
						default:
							g.pipelinePage()
						}
					})
				})
			})
		})
	})
}

func (g *guiState) sidebar(narrow func() bool) {
	ui.Column().Style(
		s.Dynamic(func() s.Attr {
			if narrow() {
				return s.Of(s.Width(64), s.Padding(6))
			}
			return s.Of(s.Width(188), s.Padding(10))
		}),
		s.Shrink(0), s.Gap(2), s.Background(colSidebar), s.Height(s.Fill),
	).Children(func() {
		// 品牌行
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(4)).Children(func() {
			ui.Box().Style(s.Size(20, 20), s.Radius(5), s.Shrink(0),
				s.Background(colCapsule), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text("A").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(colCard))
			})
			ui.Show(func() bool { return !narrow() }, func() {
				ui.Text("Ada Pack").Style(s.FontSize(13), s.FontWeight(s.Semibold),
					s.TextColor(colText), s.SingleLine(true))
			})
		})
		ui.Box().Style(s.Height(10))
		navItem := func(id, label, short string) {
			selected := func() bool { return g.nav.Get() == id }
			ui.ButtonBase().Label(label).
				Style(s.MinHeight(28), s.PaddingX(8), s.Radius(6),
					s.Cursor(s.CursorPointer), s.Justify(s.Start),
					s.Hover(s.Background(colBg)),
					s.When(selected, s.Background(colSelected))).
				OnClick(func() { g.nav.Set(id) }).
				Children(func() {
					ui.Text(func() string {
						if narrow() {
							return short
						}
						return label
					}).Style(s.FontSize(13), s.TextColor(colText), s.SingleLine(true),
						s.Dynamic(func() s.Attr {
							if selected() {
								return s.FontWeight(s.Semibold)
							}
							return s.FontWeight(s.Regular)
						}))
				})
		}
		navItem("pipeline", "流水线", "流水")
		navItem("artifacts", "产物", "产物")
		navItem("about", "关于", "关于")
		ui.Spacer()
		ui.Show(func() bool { return !narrow() }, func() {
			ui.Text("拉取 → 更新 → 版本").Style(s.FontSize(11), s.TextColor(colFaint))
			ui.Text("→ 编译 → 打包").Style(s.FontSize(11), s.TextColor(colFaint))
			ui.Box().Style(s.Height(6))
			ui.Text("ada_pack "+orDash(Version)).Style(s.FontSize(11),
				s.TextColor(colMuted), s.SingleLine(true))
			if Commit != "" {
				ui.Text(Commit).Style(s.FontSize(11), s.TextColor(colFaint), s.SingleLine(true))
			}
		})
	})
}

// topBar 低顶栏 38px(PagePack 口径):页名 + 状态。
func (g *guiState) topBar() {
	ui.Row().Style(s.Height(38), s.Gap(10), s.PaddingX(14),
		s.Align(s.Center), s.Shrink(0)).Children(func() {
		ui.Text(func() string {
			return map[string]string{
				"pipeline": "流水线", "artifacts": "产物", "about": "关于",
			}[g.nav.Get()]
		}).Style(s.FontSize(13), s.FontWeight(s.Semibold),
			s.TextColor(colText), s.SingleLine(true))
		ui.Show(func() bool { return g.version.Get() != "" }, func() {
			ui.Text(func() string { return "v" + g.version.Get() }).
				Style(s.FontSize(11), s.TextColor(colFaint), s.SingleLine(true))
		})
		ui.Spacer()
		ui.Text(g.status).Style(s.FontSize(12), s.TextColor(colMuted), s.SingleLine(true))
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

func (g *guiState) pipelinePage() {
	// 五段状态卡
	card("流水线", func() {
		for i, id := range stageOrder {
			i, id := i, id
			ev := func() StageEvent { return g.stages.Get()[id] }
			ui.Row().Style(s.Gap(10), s.Align(s.Center), s.MinHeight(26)).Children(func() {
				ui.Box().Style(s.Size(8, 8), s.Radius(4), s.Shrink(0),
					s.Dynamic(func() s.Attr {
						dot, _ := stageDot(ev().State)
						return s.Background(dot)
					}))
				ui.Text(fmt.Sprintf("%d. %s", i+1, id.Label())).
					Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colText),
						s.SingleLine(true), s.Width(76), s.Shrink(0))
				ui.Text(func() string {
					if d := ev().Detail; d != "" {
						return d
					}
					return map[StageID]string{
						StagePull: "git pull --ff-only", StageUpdate: "依赖 + 插件/preset 核对",
						StageVersion: "版本/提交/五件核对", StageCompile: "五件套编译",
						StagePackage: "plugins/presets/manifest/zip",
					}[id]
				}).Style(s.FontSize(12), s.TextColor(colMuted), s.SingleLine(true),
					s.Grow(1), s.Basis(0), s.MinWidth(0))
				ui.Text(func() string {
					_, stateText := stageDot(ev().State)
					return stateText
				}).Style(s.FontSize(12), s.SingleLine(true), s.Shrink(0),
					s.Dynamic(func() s.Attr {
						dot, _ := stageDot(ev().State)
						return s.TextColor(dot)
					}))
			})
			if i < len(stageOrder)-1 {
				ui.Box().Style(s.Height(1), s.Background(colBorder))
			}
		}
	})
	// 选项卡
	card("选项", func() {
		field("仓库根(自动探测,可改)", g.root)
		field("版本(VERSION)", g.version)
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
		ui.Row().Style(s.Gap(10), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.Button(func() string {
				if g.building.Get() {
					return "运行中…"
				}
				return "运行流水线"
			}).Disabled(g.building).OnClick(g.startBuild)
			ui.Button("打开产物目录").OnClick(g.openOutDir)
			ui.Text("产物 → dist/ada-pack/bin + plugins/ + presets/ + manifest.json + SHA256SUMS").
				Style(s.FontSize(11), s.TextColor(colMuted))
		})
	})
	// 日志卡
	card("日志", func() {
		ui.Text(func() string {
			if t := g.logText.Get(); t != "" {
				return t
			}
			return "(尚无日志)"
		}).Style(s.FontSize(11), s.TextColor(colText))
	})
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
		g.win = mygo.NewWindow(mygo.WindowOptions{
			Title:           "Ada Pack · ada_work 编译打包",
			Width:           980,
			Height:          720,
			MinWidth:        480,
			MinHeight:       520,
			StateKey:        "ada-pack-main",
			BackgroundColor: "light-dark(#f5f5f6, #1a1b1d)",
			Content:         ui.View(g.view),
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
	if len(args) > 3 {
		g.nav.Set(args[3])
	}
	stages := g.stages.Peek()
	stages[StagePull] = StageEvent{ID: StagePull, State: StageOK, Detail: "已是最新 main @ 145b4a0 ↑0 ↓0"}
	stages[StageUpdate] = StageEvent{ID: StageUpdate, State: StageOK, Detail: "依赖 5 个模块已就绪,桌面插件 16 个"}
	stages[StageVersion] = StageEvent{ID: StageVersion, State: StageOK, Detail: "v0.4.0 · 145b4a0"}
	stages[StageCompile] = StageEvent{ID: StageCompile, State: StageRunning}
	g.stages.Set(stages)
	g.status.Set("编译中…")
	g.logText.Set("== 拉取 ==\n拉取后 main @ 145b4a0 ↑0 ↓0\n== 编译 ==\n[1/5] ada Agent 运行时\n  产物 ada.exe 38.20 MB sha256 abc…\n[2/5] ada_chat 桌面主程序\n")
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
