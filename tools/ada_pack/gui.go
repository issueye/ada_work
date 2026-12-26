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
	"sync"

	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
)

// GUI:参考 PagePack 窗体风格——侧栏导航、浅灰底白卡片、胶囊
// 单选、低顶栏(38px)。PagePack 是 mygo beta retained API,ada_pack
// 是 v0.10 immediate,只借风格口径不搬组件。弹窗深度 0。
// 页:流水线(五段状态+选项+日志)/产物/关于。窄窗侧栏收窄、
// 卡片单列,不挤叠。

type guiState struct {
	mu      sync.Mutex
	win     *mygo.Window
	nav     string // pipeline / artifacts / about
	root    string
	version string
	// 平台胶囊单选:goos/goarch 成对。
	platform string
	// 目标胶囊多选。
	desktop  bool
	runtimeT bool
	relay    bool
	server   bool
	mobile   bool
	// 流水线开关胶囊。
	pull     bool
	update   bool
	clean    bool
	vet      bool
	test     bool
	zip      bool
	building bool
	status   string
	stages   map[StageID]StageEvent
	logText  string
	artsText string
	outDir   string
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
	g := &guiState{
		nav: "pipeline", platform: runtime.GOOS + "/" + runtime.GOARCH,
		desktop: true, pull: true, update: true, zip: true, status: "就绪",
		stages: map[StageID]StageEvent{},
	}
	for _, id := range stageOrder {
		g.stages[id] = StageEvent{ID: id, State: StagePending}
	}
	if wd, err := os.Getwd(); err == nil {
		if root, err := DetectRoot(wd); err == nil {
			g.root = root
		}
	}
	if g.root == "" {
		if exe, err := os.Executable(); err == nil {
			if root, err := DetectRoot(filepath.Dir(exe)); err == nil {
				g.root = root
			}
		}
	}
	if g.root != "" {
		if v, err := resolveVersion(g.root, ""); err == nil {
			g.version = v
		}
		g.outDir = filepath.Join(g.root, "dist", "ada-pack")
	}
	return g
}

func (g *guiState) goosArch() (string, string) {
	for _, p := range platforms {
		if p.id == g.platform {
			return p.goos, p.goarch
		}
	}
	return runtime.GOOS, runtime.GOARCH
}

func (g *guiState) targets() []string {
	var ts []string
	if g.desktop {
		ts = append(ts, "desktop")
	}
	if g.runtimeT {
		ts = append(ts, "runtime")
	}
	if g.relay {
		ts = append(ts, "relay")
	}
	if g.server {
		ts = append(ts, "server")
	}
	if g.mobile {
		ts = append(ts, "mobile")
	}
	return ts
}

func (g *guiState) appendLog(line string) {
	g.mu.Lock()
	g.logText += line + "\n"
	if len(g.logText) > 200_000 {
		g.logText = g.logText[len(g.logText)-150_000:]
	}
	g.mu.Unlock()
	if g.win != nil {
		g.win.Update(func() {})
	}
}

func (g *guiState) onStage(ev StageEvent) {
	g.mu.Lock()
	g.stages[ev.ID] = ev
	if ev.State == StageRunning {
		g.status = ev.ID.Label() + "中…"
	}
	g.mu.Unlock()
	if g.win != nil {
		g.win.Update(func() {})
	}
}

func (g *guiState) startBuild() {
	g.mu.Lock()
	if g.building {
		g.mu.Unlock()
		return
	}
	g.building = true
	g.status = "流水线运行中…"
	g.logText = ""
	g.artsText = ""
	for _, id := range stageOrder {
		g.stages[id] = StageEvent{ID: id, State: StagePending}
	}
	goos, goarch := g.goosArch()
	cfg := Config{
		Root: g.root, Targets: g.targets(), GOOS: goos, GOARCH: goarch,
		Version: g.version, Clean: g.clean, Vet: g.vet, Test: g.test,
		Zip: g.zip, Strip: true, Pull: g.pull, Update: g.update,
		OnStage: g.onStage,
	}
	g.mu.Unlock()
	go func() {
		res, err := Build(cfg, g.appendLog)
		g.mu.Lock()
		g.building = false
		if err != nil {
			g.status = "失败: " + err.Error()
		} else {
			g.status = fmt.Sprintf("完成 v%s %s", res.Version, res.Commit)
			g.outDir = res.OutDir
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
			g.artsText = sb.String()
		}
		g.mu.Unlock()
		if g.win != nil {
			g.win.Update(func() {})
		}
	}()
}

func (g *guiState) openOutDir() {
	dir := g.outDir
	if dir == "" && g.root != "" {
		dir = filepath.Join(g.root, "dist", "ada-pack")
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
	colBg       = mui.RGB(245, 245, 246) // 主区浅灰
	colSidebar  = mui.RGB(238, 238, 240)
	colCard     = mui.RGB(255, 255, 255)
	colBorder   = mui.RGB(228, 228, 231)
	colText     = mui.RGB(27, 27, 30)
	colMuted    = mui.RGB(98, 98, 106)
	colFaint    = mui.RGB(155, 155, 162)
	colSelected = mui.RGB(233, 233, 237) // 侧栏选中一档灰
	colAccent   = mui.RGB(94, 106, 210)  // 只绑运行状态小信号
	colOK       = mui.RGB(46, 125, 90)
	colFail     = mui.RGB(192, 57, 43)
	colCapsule  = mui.RGB(27, 27, 30) // 胶囊选中:深底白字(PagePack 口径)
)

func (g *guiState) view(c *mui.Context) {
	w, _ := c.Size()
	narrow := w > 0 && w < 760
	mui.Row(c).Gap(0).Grow(1).Basis(0).MinWidth(0).MinHeight(0).AlignItems(mui.Stretch).Background(colBg).Children(func() {
		g.sidebar(c, narrow)
		mui.Box(c).Width(1).Shrink(0).Background(colBorder)
		mui.Column(c).Gap(0).Grow(1).Basis(0).MinWidth(0).MinHeight(0).AlignSelf(mui.Stretch).Children(func() {
			g.topBar(c)
			mui.Box(c).Height(1).Shrink(0).Background(colBorder)
			mui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
				mui.Column(c).Gap(12).Padding(12).Children(func() {
					switch g.nav {
					case "artifacts":
						g.artifactsPage(c)
					case "about":
						g.aboutPage(c)
					default:
						g.pipelinePage(c)
					}
				})
			})
		})
	})
}

func (g *guiState) sidebar(c *mui.Context, narrow bool) {
	width := float32(188)
	if narrow {
		width = 64
	}
	pad := float32(10)
	if narrow {
		pad = 6
	}
	mui.Column(c).Width(width).Shrink(0).Gap(2).Padding(pad).AlignSelf(mui.Stretch).Background(colSidebar).Children(func() {
		// 品牌行
		mui.Row(c).Gap(8).AlignItems(mui.Center).Padding(4).Children(func() {
			mui.Box(c).Size(20, 20).Radius(5).Shrink(0).Background(colCapsule).Center().Children(func() {
				mui.Text(c, "A").FontSize(12).FontWeight(700).TextColor(colCard)
			})
			if !narrow {
				mui.Text(c, "Ada Pack").FontSize(13).FontWeight(600).TextColor(colText).SingleLine()
			}
		})
		mui.Box(c).Height(10)
		navItem := func(id, label, short string) {
			row := mui.ButtonBase(c).Label(label).Row().Gap(8).AlignItems(mui.Center).Justify(mui.Start).
				MinHeight(28).PaddingX(8).Radius(6).Cursor(mui.CursorPointer).AlignSelf(mui.Stretch)
			if g.nav == id {
				row.Background(colSelected)
			} else if row.Hovered() {
				row.Background(colBg)
			}
			row.OnClick(func() { g.nav = id })
			row.Children(func() {
				text := label
				if narrow {
					text = short
				}
				weight := 400
				if g.nav == id {
					weight = 600
				}
				mui.Text(c, text).FontSize(13).FontWeight(weight).TextColor(colText).SingleLine()
			})
		}
		navItem("pipeline", "流水线", "流水")
		navItem("artifacts", "产物", "产物")
		navItem("about", "关于", "关于")
		mui.Spacer(c)
		if !narrow {
			mui.Text(c, "拉取 → 更新 → 版本").FontSize(11).TextColor(colFaint)
			mui.Text(c, "→ 编译 → 打包").FontSize(11).TextColor(colFaint)
			mui.Box(c).Height(6)
			mui.Text(c, "ada_pack "+orDash(Version)).FontSize(11).TextColor(colMuted).SingleLine()
			if Commit != "" {
				mui.Text(c, Commit).FontSize(11).TextColor(colFaint).SingleLine()
			}
		}
	})
}

// topBar 低顶栏 38px(PagePack 口径):页名 + 状态。
func (g *guiState) topBar(c *mui.Context) {
	title := map[string]string{"pipeline": "流水线", "artifacts": "产物", "about": "关于"}[g.nav]
	mui.Row(c).Height(38).Gap(10).PaddingX(14).AlignItems(mui.Center).Shrink(0).Children(func() {
		mui.Text(c, title).FontSize(13).FontWeight(600).TextColor(colText).SingleLine()
		if g.version != "" {
			mui.Text(c, "v"+g.version).FontSize(11).TextColor(colFaint).SingleLine()
		}
		mui.Spacer(c)
		mui.Text(c, g.status).FontSize(12).TextColor(colMuted).SingleLine()
	})
}

func card(c *mui.Context, title string, body func()) {
	mui.Column(c).Gap(10).Padding(14).Radius(10).Border(1, colBorder).Background(colCard).Children(func() {
		mui.Text(c, title).FontSize(13).FontWeight(600).TextColor(colText)
		body()
	})
}

func field(c *mui.Context, label string, value *string) {
	mui.Column(c).Gap(4).Children(func() {
		mui.Text(c, label).FontSize(11).TextColor(colMuted)
		mui.TextInput(c, value)
	})
}

// capsule 胶囊单选/开关:选中深底白字,未选白底发丝边灰字。
func capsule(c *mui.Context, label string, selected bool, onClick func()) {
	b := mui.ButtonBase(c).Label(label).Row().AlignItems(mui.Center).Center().
		MinHeight(26).PaddingX(12).Radius(999).Cursor(mui.CursorPointer).Shrink(0)
	textCol := colMuted
	if selected {
		b.Background(colCapsule).Border(1, colCapsule)
		textCol = colCard
	} else {
		b.Background(colCard).Border(1, colBorder)
		if b.Hovered() {
			textCol = colText
		}
	}
	b.OnClick(onClick)
	b.Children(func() {
		mui.Text(c, label).FontSize(12).TextColor(textCol).SingleLine()
	})
}

func capsuleRow(c *mui.Context, label string, items func()) {
	mui.Column(c).Gap(6).Children(func() {
		mui.Text(c, label).FontSize(11).TextColor(colMuted)
		mui.Row(c).Gap(6).Wrap().Children(items)
	})
}

func stageDot(state StageState) (mui.Color, string) {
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

func (g *guiState) pipelinePage(c *mui.Context) {
	// 五段状态卡
	card(c, "流水线", func() {
		g.mu.Lock()
		stages := make(map[StageID]StageEvent, len(g.stages))
		for k, v := range g.stages {
			stages[k] = v
		}
		g.mu.Unlock()
		for i, id := range stageOrder {
			ev := stages[id]
			dot, stateText := stageDot(ev.State)
			mui.Row(c).Gap(10).AlignItems(mui.Center).MinHeight(26).Children(func() {
				mui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(dot)
				mui.Text(c, fmt.Sprintf("%d. %s", i+1, id.Label())).FontSize(13).FontWeight(500).
					TextColor(colText).SingleLine().Width(76).Shrink(0)
				detail := ev.Detail
				if detail == "" {
					detail = map[StageID]string{
						StagePull: "git pull --ff-only", StageUpdate: "依赖 + 插件/preset 核对",
						StageVersion: "版本/提交/五件核对", StageCompile: "五件套编译",
						StagePackage: "plugins/presets/manifest/zip",
					}[id]
				}
				mui.Text(c, detail).FontSize(12).TextColor(colMuted).SingleLine().
					Grow(1).Basis(0).MinWidth(0)
				mui.Text(c, stateText).FontSize(12).TextColor(dot).SingleLine().Shrink(0)
			})
			if i < len(stageOrder)-1 {
				mui.Box(c).Height(1).Background(colBorder)
			}
		}
	})
	// 选项卡
	card(c, "选项", func() {
		field(c, "仓库根(自动探测,可改)", &g.root)
		mui.Row(c).Gap(12).Children(func() {
			mui.Box(c).Grow(1).Basis(0).MinWidth(0).Children(func() { field(c, "版本(VERSION)", &g.version) })
		})
		capsuleRow(c, "平台", func() {
			for _, p := range platforms {
				p := p
				capsule(c, p.label, g.platform == p.id, func() { g.platform = p.id })
			}
		})
		capsuleRow(c, "目标", func() {
			capsule(c, "桌面五件套", g.desktop, func() { g.desktop = !g.desktop })
			capsule(c, "运行时", g.runtimeT, func() { g.runtimeT = !g.runtimeT })
			capsule(c, "Relay", g.relay, func() { g.relay = !g.relay })
			capsule(c, "Server", g.server, func() { g.server = !g.server })
			capsule(c, "移动端", g.mobile, func() { g.mobile = !g.mobile })
		})
		capsuleRow(c, "流水线开关", func() {
			capsule(c, "拉取", g.pull, func() { g.pull = !g.pull })
			capsule(c, "更新", g.update, func() { g.update = !g.update })
			capsule(c, "清理产物", g.clean, func() { g.clean = !g.clean })
			capsule(c, "vet 前置", g.vet, func() { g.vet = !g.vet })
			capsule(c, "test 前置", g.test, func() { g.test = !g.test })
			capsule(c, "打 zip", g.zip, func() { g.zip = !g.zip })
		})
		mui.Text(c, "桌面五件套 = ada 运行时 + ada_chat + ada_pty + computer_use + ada_index + plugins/ + presets/;拉取只 ff-only,脏工作区拒绝;移动端需 Android SDK/NDK/JDK").FontSize(11).TextColor(colFaint)
		mui.Row(c).Gap(10).AlignItems(mui.Center).Wrap().Children(func() {
			label := "运行流水线"
			if g.building {
				label = "运行中…"
			}
			mui.Button(c, label).OnClick(func() { g.startBuild() })
			mui.Button(c, "打开产物目录").OnClick(func() { g.openOutDir() })
			mui.Text(c, "产物 → dist/ada-pack/bin + plugins/ + presets/ + manifest.json + SHA256SUMS").FontSize(11).TextColor(colMuted)
		})
	})
	// 日志卡
	card(c, "日志", func() {
		g.mu.Lock()
		text := g.logText
		g.mu.Unlock()
		if text == "" {
			text = "(尚无日志)"
		}
		mui.Text(c, text).FontSize(11).TextColor(colText)
	})
}

func (g *guiState) artifactsPage(c *mui.Context) {
	card(c, "产物", func() {
		if g.artsText == "" {
			mui.Text(c, "尚无本次产物。运行流水线后这里列五件套大小/SHA256/注入版本与 plugins/zip。").FontSize(12).TextColor(colMuted)
		} else {
			mui.Text(c, g.artsText).FontSize(11).TextColor(colText)
		}
		mui.Row(c).Gap(10).AlignItems(mui.Center).Children(func() {
			mui.Button(c, "打开产物目录").OnClick(func() { g.openOutDir() })
			mui.Text(c, g.outDir).FontSize(11).TextColor(colFaint).SingleLine().Grow(1).Basis(0).MinWidth(0)
		})
	})
	card(c, "已有五件核对", func() {
		if g.root == "" {
			mui.Text(c, "未探测到仓库根。").FontSize(12).TextColor(colMuted)
			return
		}
		goos, _ := g.goosArch()
		notes := checkExistingPieces(g.outDir, goos, gitCommit(g.root))
		for _, n := range notes {
			col := colMuted
			if strings.Contains(n, "旧提交") || strings.Contains(n, "缺失") {
				col = colFail
			} else if strings.Contains(n, "同批") {
				col = colOK
			}
			mui.Text(c, "– "+n).FontSize(12).TextColor(col).SingleLine()
		}
		mui.Text(c, "与当前提交 "+orDash(gitCommit(g.root))+" 对照;混批/旧件运行流水线即同批换新。").FontSize(11).TextColor(colFaint)
	})
}

func (g *guiState) aboutPage(c *mui.Context) {
	card(c, "关于 Ada Pack", func() {
		mui.Text(c, "ada_pack "+orDash(Version)+" · "+orDash(Commit)+" · "+orDash(BuildTime)).FontSize(12).TextColor(colText)
		mui.Text(c, "ada_work 编译打包的单一事实源:拉取 → 更新 → 版本 → 编译 → 打包一条流水线,GUI 与 CLI 同口径。").FontSize(12).TextColor(colMuted)
		mui.Text(c, "CLI:ada_pack pipeline --goos windows --goarch amd64 一键;ada_pack status 只读核对。").FontSize(12).TextColor(colMuted)
		mui.Text(c, "拉取只 git pull --ff-only,工作区脏或无上游拒绝,不 stash 不 rebase;更新只 go mod download,不改 go.mod。").FontSize(12).TextColor(colMuted)
		mui.Text(c, "桌面五件套必须同目录同批换新:ada 运行时里有 Go 内置插件,只换桌面会跑旧运行时。").FontSize(12).TextColor(colMuted)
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
			Content:         mui.View(g.view),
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
		g.nav = args[3]
	}
	g.stages[StagePull] = StageEvent{ID: StagePull, State: StageOK, Detail: "已是最新 main @ 145b4a0 ↑0 ↓0"}
	g.stages[StageUpdate] = StageEvent{ID: StageUpdate, State: StageOK, Detail: "依赖 5 个模块已就绪,桌面插件 16 个"}
	g.stages[StageVersion] = StageEvent{ID: StageVersion, State: StageOK, Detail: "v0.4.0 · 145b4a0"}
	g.stages[StageCompile] = StageEvent{ID: StageCompile, State: StageRunning}
	g.status = "编译中…"
	g.logText = "== 拉取 ==\n拉取后 main @ 145b4a0 ↑0 ↓0\n== 编译 ==\n[1/5] ada Agent 运行时\n  产物 ada.exe 38.20 MB sha256 abc…\n[2/5] ada_chat 桌面主程序\n"
	g.artsText = "ada.exe  38.20 MB\n  sha256 0123456789abcdef…  版本 0.4.0 提交 145b4a0\nada_chat.exe  42.10 MB\n  sha256 fedcba9876543210…  版本 0.4.0 提交 145b4a0\nplugins/ 16 个\nzip: dist/ada-pack/ada-0.4.0-windows-amd64.zip\n"
	img := mui.Render(g.view, w, h, 1)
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
