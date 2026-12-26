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

// GUI:单页,弹窗深度 0。左列选项、右列日志+产物;窄窗纵向堆叠。
type guiState struct {
	mu       sync.Mutex
	win      *mygo.Window
	root     string
	version  string
	goos     string
	goarch   string
	desktop  bool
	runtimeT bool
	relay    bool
	server   bool
	mobile   bool
	clean    bool
	vet      bool
	test     bool
	zip      bool
	building bool
	status   string
	logText  string
	artsText string
	outDir   string
}

func newGUIState() *guiState {
	g := &guiState{
		goos: runtime.GOOS, goarch: runtime.GOARCH,
		desktop: true, zip: true, status: "就绪",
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
	// 日志封顶,避免长构建把界面拖死。
	if len(g.logText) > 200_000 {
		g.logText = g.logText[len(g.logText)-150_000:]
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
	g.status = "构建中…"
	g.logText = ""
	g.artsText = ""
	cfg := Config{
		Root: g.root, Targets: g.targets(), GOOS: g.goos, GOARCH: g.goarch,
		Version: g.version, Clean: g.clean, Vet: g.vet, Test: g.test,
		Zip: g.zip, Strip: true,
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

var (
	colBg     = mui.RGB(252, 251, 249)
	colCard   = mui.RGB(255, 255, 255)
	colBorder = mui.RGB(230, 228, 224)
	colText   = mui.RGB(38, 36, 33)
	colMuted  = mui.RGB(120, 116, 110)
	colAccent = mui.RGB(46, 125, 90)
)

func (g *guiState) view(c *mui.Context) {
	mui.Column(c).Gap(0).Grow(1).Basis(0).MinWidth(0).MinHeight(0).Background(colBg).Children(func() {
		// 顶栏
		mui.Row(c).Gap(10).Padding(14).AlignItems(mui.Center).Children(func() {
			mui.Text(c, "Ada Pack").FontSize(17).FontWeight(700).TextColor(colText)
			mui.Text(c, "ada_work 编译打包").FontSize(12).TextColor(colMuted)
			mui.Spacer(c)
			mui.Text(c, g.status).FontSize(12).TextColor(colAccent).SingleLine()
		})
		mui.Box(c).Height(1).Background(colBorder)
		mui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
			mui.Column(c).Gap(14).Padding(16).Children(func() {
				g.optionsCard(c)
				g.logCard(c)
				if g.artsText != "" {
					g.artifactsCard(c)
				}
			})
		})
	})
}

func card(c *mui.Context, title string, body func()) {
	mui.Column(c).Gap(10).Padding(14).Radius(10).Background(colCard).Children(func() {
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

func (g *guiState) optionsCard(c *mui.Context) {
	card(c, "构建选项", func() {
		field(c, "仓库根(自动探测,可改)", &g.root)
		mui.Row(c).Gap(12).Children(func() {
			mui.Box(c).Grow(1).Basis(0).MinWidth(0).Children(func() { field(c, "版本(VERSION)", &g.version) })
			mui.Box(c).Grow(1).Basis(0).MinWidth(0).Children(func() { field(c, "GOOS", &g.goos) })
			mui.Box(c).Grow(1).Basis(0).MinWidth(0).Children(func() { field(c, "GOARCH", &g.goarch) })
		})
		mui.Text(c, "目标").FontSize(11).TextColor(colMuted)
		mui.Row(c).Gap(16).Children(func() {
			mui.Checkbox(c, &g.desktop, "桌面配套")
			mui.Checkbox(c, &g.runtimeT, "运行时")
			mui.Checkbox(c, &g.relay, "Relay")
			mui.Checkbox(c, &g.server, "Server")
			mui.Checkbox(c, &g.mobile, "移动端")
		})
		mui.Text(c, "桌面配套 = ada_chat + ada_pty + computer_use + ada_index;移动端需 Android SDK/NDK/JDK").FontSize(11).TextColor(colMuted)
		mui.Row(c).Gap(16).Children(func() {
			mui.Checkbox(c, &g.clean, "清理产物")
			mui.Checkbox(c, &g.vet, "vet 前置")
			mui.Checkbox(c, &g.test, "test 前置")
			mui.Checkbox(c, &g.zip, "打 zip")
		})
		mui.Row(c).Gap(10).AlignItems(mui.Center).Children(func() {
			label := "开始构建"
			if g.building {
				label = "构建中…"
			}
			mui.Button(c, label).OnClick(func() { g.startBuild() })
			mui.Button(c, "打开产物目录").OnClick(func() { g.openOutDir() })
			mui.Text(c, "产物 → dist/ada-pack/bin + plugins/ + manifest.json + SHA256SUMS").FontSize(11).TextColor(colMuted)
		})
	})
}

func (g *guiState) logCard(c *mui.Context) {
	card(c, "构建日志", func() {
		g.mu.Lock()
		text := g.logText
		g.mu.Unlock()
		if text == "" {
			text = "(尚无日志)"
		}
		mui.Text(c, text).FontSize(11).TextColor(colText)
	})
}

func (g *guiState) artifactsCard(c *mui.Context) {
	card(c, "产物", func() {
		mui.Text(c, g.artsText).FontSize(11).TextColor(colText)
	})
}

func runGUI() {
	mygo.App.SetLocale("zh-Hans")
	g := newGUIState()
	mygo.App.WhenReady(func() {
		g.win = mygo.NewWindow(mygo.WindowOptions{
			Title:           "Ada Pack · ada_work 编译打包",
			Width:           920,
			Height:          720,
			MinWidth:        480,
			MinHeight:       520,
			StateKey:        "ada-pack-main",
			BackgroundColor: "light-dark(#fcfbf9, #211f1c)",
			Content:         mui.View(g.view),
		})
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// cmdScreenshot 无头渲染 GUI 到 PNG,验证宽/窄布局不挤叠。
func cmdScreenshot(args []string) int {
	out := "ada-pack.png"
	w, h := 920, 720
	if len(args) > 0 {
		out = args[0]
	}
	if len(args) > 2 {
		w, _ = strconv.Atoi(args[1])
		h, _ = strconv.Atoi(args[2])
	}
	g := newGUIState()
	g.logText = "[1/4] ada_chat 桌面主程序\n  产物 ada_chat.exe 42.10 MB sha256 abc…\n构建完成\n"
	g.artsText = "ada_chat.exe  42.10 MB\n  sha256 0123456789abcdef…  版本 0.4.0 提交 8b66f0c\n"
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
