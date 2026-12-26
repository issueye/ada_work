// ada_pack 构建引擎:ada_work 编译打包的单一事实源。
//
// 此前构建口径散在 build_desktop.bat / ada_chat/build.bat /
// ada_go/scripts/build.ps1 / package.ps1 四处,版本注入、ldflags、
// 产物命名各写一份,换没换新版都无从核对。本引擎把「编什么、
// 怎么编、注入什么、产物放哪」收敛到一处,GUI 与 CLI 共用。
package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

// 构建目标。desktop 是桌面配套(主程序+三个 sidecar),runtime 是
// agent 运行时四件,relay 单独部署,server 只编 ada 入口,
// mobile 走 mygo 移动构建链(需 Android SDK/NDK/JDK)。
var targetNames = []string{"desktop", "runtime", "relay", "server", "mobile"}

type Config struct {
	Root    string   // ada_work 仓库根
	Targets []string // desktop/runtime/relay/server/mobile
	GOOS    string
	GOARCH  string
	Version string // 空=读 VERSION
	OutDir  string // 空=<root>/dist/ada-pack
	Clean   bool   // 构建前清产物目录
	Vet     bool   // 构建前 go vet(相关模块)
	Test    bool   // 构建前 go test(相关模块,慢)
	Zip     bool   // 产物打 zip
	Strip   bool   // -s -w(默认开,发布口径)
	Pull    bool   // 流水线拉取段:git pull --ff-only(脏/无上游拒绝)
	Update  bool   // 流水线更新段:go mod download + 插件/preset 核对
	// OnStage 流水线每段状态变化回调(GUI 分步展示),可空。
	OnStage func(StageEvent)
}

type Artifact struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
	Version string `json:"version,omitempty"` // 二进制内检出的注入版本
	Commit  string `json:"commit,omitempty"`
}

type Result struct {
	Version   string
	Commit    string
	BuildTime string
	OutDir    string
	Artifacts []Artifact
	// Plugins 是桌面目标同步拷进 <OutDir>/plugins/ 的插件 id 清单。
	Plugins []string
	ZipPath string
	// Stages 是流水线五段最终状态;Git 是版本段的仓库快照。
	Stages []StageEvent
	Git    GitInfo
}

type step struct {
	name string
	dir  string // 工作目录(相对 root 或绝对)
	args []string
	env  []string
	out  string // 产物路径(相对 OutDir),空=非产物步骤
	kind string // desktop/runtime/relay/server/mobile/check
}

// DetectRoot 从 start 向上找 ada_work 仓库根(VERSION+ada_go+ada_chat)。
func DetectRoot(start string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		if isRepoRoot(dir) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("未找到 ada_work 仓库根(向上无 VERSION+ada_go+ada_chat): %s", start)
		}
		dir = parent
	}
}

func isRepoRoot(dir string) bool {
	for _, p := range []string{"VERSION", "ada_go/go.mod", "ada_chat/go.mod"} {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			return false
		}
	}
	return true
}

var versionRe = regexp.MustCompile(`^(?:(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)(?:-dev\.[1-9]\d*)?|dev(?:-[0-9a-fA-F]{7,40})?)$`)

func resolveVersion(root, explicit string) (string, error) {
	ver := strings.TrimSpace(explicit)
	if ver == "" {
		b, err := os.ReadFile(filepath.Join(root, "VERSION"))
		if err == nil {
			ver = strings.TrimSpace(string(b))
		}
	}
	if ver == "" {
		ver = "dev"
	}
	if !versionRe.MatchString(ver) {
		return "", fmt.Errorf("版本号不符合 VERSIONING.md 规则(X.Y.Z 或 X.Y.Z-dev.N): %s", ver)
	}
	return ver, nil
}

func gitCommit(root string) string {
	cmd := command("git", "rev-parse", "--short", "HEAD")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func (c *Config) normalize() error {
	if c.Root == "" {
		wd, _ := os.Getwd()
		root, err := DetectRoot(wd)
		if err != nil {
			// GUI 双击启动时 cwd 不定,再试可执行文件旁。
			if exe, e := os.Executable(); e == nil {
				root, err = DetectRoot(filepath.Dir(exe))
			}
		}
		if err != nil {
			return err
		}
		c.Root = root
	}
	if !isRepoRoot(c.Root) {
		return fmt.Errorf("不是 ada_work 仓库根: %s", c.Root)
	}
	if len(c.Targets) == 0 {
		c.Targets = []string{"desktop"}
	}
	for _, t := range c.Targets {
		ok := false
		for _, n := range targetNames {
			if t == n {
				ok = true
			}
		}
		if !ok {
			return fmt.Errorf("未知目标 %q(可选 %s)", t, strings.Join(targetNames, "/"))
		}
	}
	if c.GOOS == "" {
		c.GOOS = runtime.GOOS
	}
	if c.GOARCH == "" {
		c.GOARCH = runtime.GOARCH
	}
	if c.OutDir == "" {
		c.OutDir = filepath.Join(c.Root, "dist", "ada-pack")
	}
	return nil
}

func ext(goos string) string {
	if goos == "windows" {
		return ".exe"
	}
	return ""
}

// plan 生成构建步骤。ldflags 口径与既有脚本一致:
//   - ada_chat: -trimpath -tags mygo_noinspector,Windows 加 windowsgui,
//     注入 app.Version/Commit/BuildTime + mygo.production=1
//   - sidecar: 同上但控制台子系统(ada_pty 必须),注入 main.Commit/BuildTime
//   - ada_go 命令: 注入 platform/version.Build/Commit/BuildTime
func (c *Config) plan(ver, commit, buildTime string) []step {
	e := ext(c.GOOS)
	bin := func(name string) string { return filepath.Join(c.OutDir, "bin", name+e) }
	env := []string{"GOOS=" + c.GOOS, "GOARCH=" + c.GOARCH, "CGO_ENABLED=0"}
	strip := ""
	if c.Strip {
		strip = "-s -w "
	}
	var steps []step
	seen := map[string]bool{}
	add := func(s step) {
		if s.out != "" {
			if seen[s.out] {
				return
			}
			seen[s.out] = true
		}
		steps = append(steps, s)
	}

	chatLd := strip + "-X github.com/egoist/mygo.production=1" +
		" -X ada_chat/internal/app.Version=" + ver +
		" -X ada_chat/internal/app.Commit=" + commit +
		" -X ada_chat/internal/app.BuildTime=" + buildTime
	if c.GOOS == "windows" {
		chatLd = strip + "-H=windowsgui -X github.com/egoist/mygo.production=1" +
			" -X ada_chat/internal/app.Version=" + ver +
			" -X ada_chat/internal/app.Commit=" + commit +
			" -X ada_chat/internal/app.BuildTime=" + buildTime
	}
	sidecarLd := strip + "-X github.com/egoist/mygo.production=1 -X main.Commit=" + commit +
		" -X main.BuildTime=" + buildTime
	ptyLd := sidecarLd
	goLd := strip + "-X github.com/issueye/ada_go_v2/platform/version.Build=" + ver +
		" -X github.com/issueye/ada_go_v2/platform/version.Commit=" + commit +
		" -X github.com/issueye/ada_go_v2/platform/version.BuildTime=" + buildTime

	desktop := func() {
		// ada 运行时必须随桌面一起交付:agent-loop/ada:prompt shim 等 Go
		// 内置插件编译在 ada.exe 里,只换桌面四件套+plugins 时机器人仍跑
		// 旧运行时(2026-12-26 缓存骤降修复因此没生效,plan 尾部段仍是
		// system 角色被网关提起)。桌面目标默认带上同提交的 ada。
		add(step{name: "ada Agent 运行时", dir: "ada_go", kind: "desktop", env: env,
			args: []string{"build", "-trimpath", "-ldflags", goLd, "-o", bin("ada"), "./cmd/ada"},
			out:  bin("ada")})
		add(step{name: "ada_chat 桌面主程序", dir: "ada_chat", kind: "desktop", env: env,
			args: []string{"build", "-trimpath", "-tags", "mygo_noinspector", "-ldflags", chatLd, "-o", bin("ada_chat"), "./cmd/ada_chat"},
			out:  bin("ada_chat")})
		add(step{name: "ada_pty 终端 sidecar", dir: "plugins/ada_kako", kind: "desktop", env: env,
			args: []string{"build", "-trimpath", "-tags", "mygo_noinspector", "-ldflags", ptyLd, "-o", bin("ada_pty"), "./cmd/ada_pty"},
			out:  bin("ada_pty")})
		add(step{name: "computer_use 屏幕 sidecar", dir: "plugins/computer_use", kind: "desktop", env: env,
			args: []string{"build", "-trimpath", "-tags", "mygo_noinspector", "-ldflags", sidecarLd, "-o", bin("computer_use"), "./cmd/computer_use"},
			out:  bin("computer_use")})
		add(step{name: "ada_index 索引 sidecar", dir: "plugins/ada_index", kind: "desktop", env: env,
			args: []string{"build", "-trimpath", "-tags", "mygo_noinspector", "-ldflags", sidecarLd, "-o", bin("ada_index"), "./cmd/ada_index"},
			out:  bin("ada_index")})
	}
	runtimeCmd := func(name string) {
		add(step{name: name + " 运行时", dir: "ada_go", kind: "runtime", env: env,
			args: []string{"build", "-trimpath", "-ldflags", goLd, "-o", bin(name), "./cmd/" + name},
			out:  bin(name)})
	}

	for _, t := range c.Targets {
		switch t {
		case "desktop":
			desktop()
		case "runtime":
			for _, n := range []string{"ada", "ada-relay", "ada-demo", "ada-ts-demo"} {
				runtimeCmd(n)
			}
		case "relay":
			runtimeCmd("ada-relay")
		case "server":
			runtimeCmd("ada")
		case "mobile":
			// 移动端走 mygo 构建链产 APK/AAB,不走 GOOS 交叉编译;
			// 需 Android SDK/NDK/JDK,缺失时 mygo doctor 给诊断。
			add(step{name: "ada_mobile Android 包", dir: "ada_mobile", kind: "mobile",
				args: []string{"tool", "mygo", "build", "-platform", "android/arm64"}})
		}
	}
	return steps
}

// checkSteps 是 vet/test 前置:只查主模块(ada_go/ada_chat),
// sidecar 小模块不单独 vet/test,避免既有失败面扩大。
func (c *Config) checkSteps() []step {
	mods := map[string]bool{}
	for _, t := range c.Targets {
		switch t {
		case "desktop":
			mods["ada_chat"] = true
			mods["ada_go"] = true // 桌面目标含 ada 运行时,同查
		case "runtime", "relay", "server":
			mods["ada_go"] = true
		}
	}
	var dirs []string
	for d := range mods {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	var steps []step
	for _, d := range dirs {
		if c.Vet {
			steps = append(steps, step{name: "vet " + d, dir: d, kind: "check", args: []string{"vet", "./..."}})
		}
		if c.Test {
			steps = append(steps, step{name: "test " + d, dir: d, kind: "check", args: []string{"test", "./..."}})
		}
	}
	return steps
}

type Logger func(line string)

// Build 执行一体化流水线:拉取 → 更新 → 版本 → 编译 → 打包。
// log 实时回调每行输出;OnStage 回调每段状态;失败定位到段与步骤。
// Pull/Update 关闭时对应段记 skipped,其余口径与旧 Build 一致。
func Build(cfg Config, log Logger) (*Result, error) {
	if log == nil {
		log = func(string) {}
	}
	if err := cfg.normalize(); err != nil {
		return nil, err
	}
	stages := map[StageID]StageEvent{}
	emit := func(id StageID, state StageState, detail string) {
		ev := StageEvent{ID: id, State: state, Detail: detail}
		stages[id] = ev
		if cfg.OnStage != nil {
			cfg.OnStage(ev)
		}
	}
	for _, id := range stageOrder {
		emit(id, StagePending, "")
	}
	// run 跑一段:running → ok/failed,失败错误带段名定位。
	run := func(id StageID, fn func() (string, error)) error {
		emit(id, StageRunning, "")
		log(fmt.Sprintf("== %s ==", id.Label()))
		detail, err := fn()
		if err != nil {
			emit(id, StageFailed, err.Error())
			return fmt.Errorf("%s段失败: %w", id.Label(), err)
		}
		emit(id, StageOK, detail)
		return nil
	}
	skip := func(id StageID, why string) {
		emit(id, StageSkipped, why)
		log(fmt.Sprintf("== %s == 跳过(%s)", id.Label(), why))
	}

	log(fmt.Sprintf("仓库 %s", cfg.Root))
	log(fmt.Sprintf("产物目录 %s", cfg.OutDir))

	// 1 拉取
	if cfg.Pull {
		if err := run(StagePull, func() (string, error) { return stagePull(cfg, log) }); err != nil {
			return nil, err
		}
	} else {
		skip(StagePull, "未启用")
	}

	// 2 更新
	if cfg.Update {
		if err := run(StageUpdate, func() (string, error) { return stageUpdate(cfg, log) }); err != nil {
			return nil, err
		}
	} else {
		skip(StageUpdate, "未启用")
	}

	// 3 版本:解析版本/提交、git 快照、旧五件混批核对。
	var ver, commit string
	var git GitInfo
	buildTime := time.Now().UTC().Format("2006-01-02T15:04:05Z")
	if err := run(StageVersion, func() (string, error) {
		v, err := resolveVersion(cfg.Root, cfg.Version)
		if err != nil {
			return "", err
		}
		ver = v
		commit = gitCommit(cfg.Root)
		git, _ = gitStatus(cfg.Root) // 非 git 仓库不阻断构建,快照为空
		log(fmt.Sprintf("版本 %s 提交 %s 目标 %s 平台 %s/%s", ver, commit, strings.Join(cfg.Targets, ","), cfg.GOOS, cfg.GOARCH))
		if git.Branch != "" {
			log("git " + git.Summary())
			if git.Dirty > 0 {
				log(fmt.Sprintf("警告: 工作区脏 %d 个文件,产物提交号 %s 不含未提交改动", git.Dirty, commit))
			}
			if git.Behind > 0 {
				log(fmt.Sprintf("警告: 落后上游 %d 个提交(未拉取)", git.Behind))
			}
		}
		if hasTarget(cfg.Targets, "desktop") && !cfg.Clean {
			notes := checkExistingPieces(cfg.OutDir, cfg.GOOS, commit)
			log("已有五件核对: " + strings.Join(notes, " · "))
		}
		return fmt.Sprintf("v%s · %s", ver, orDash(commit)), nil
	}); err != nil {
		return nil, err
	}

	// 4 编译
	var artifacts []Artifact
	if err := run(StageCompile, func() (string, error) {
		if cfg.Clean {
			if err := os.RemoveAll(cfg.OutDir); err != nil {
				return "", fmt.Errorf("清理产物目录失败: %w", err)
			}
			log("已清理产物目录")
		}
		if err := os.MkdirAll(filepath.Join(cfg.OutDir, "bin"), 0o755); err != nil {
			return "", err
		}
		steps := append(cfg.checkSteps(), cfg.plan(ver, commit, buildTime)...)
		for i, s := range steps {
			log(fmt.Sprintf("[%d/%d] %s", i+1, len(steps), s.name))
			if err := runStep(cfg.Root, s, log); err != nil {
				return "", fmt.Errorf("步骤失败: %s: %w", s.name, err)
			}
			if s.out != "" {
				a, err := inspectArtifact(s.out, ver, commit)
				if err != nil {
					return "", fmt.Errorf("产物核对失败: %s: %w", s.name, err)
				}
				artifacts = append(artifacts, a)
				log(fmt.Sprintf("  产物 %s %.2f MB sha256 %s…", a.Name, float64(a.Size)/1e6, a.SHA256[:12]))
				if commit != "" && a.Commit != commit {
					log(fmt.Sprintf("  警告: %s 未检出注入提交 %s", a.Name, commit))
				}
			}
			if s.kind == "mobile" {
				log("  移动端产物在 ada_mobile/dist/android/(APK/AAB)")
			}
		}
		return fmt.Sprintf("%d 个产物", len(artifacts)), nil
	}); err != nil {
		return nil, err
	}

	// 5 打包:plugins/presets 同步 + manifest + SHA256SUMS + zip。
	res := &Result{Version: ver, Commit: commit, BuildTime: buildTime, OutDir: cfg.OutDir, Artifacts: artifacts, Git: git}
	if err := run(StagePackage, func() (string, error) {
		if hasTarget(cfg.Targets, "desktop") {
			ids, err := copyDesktopPlugins(cfg.Root, cfg.OutDir, log)
			if err != nil {
				return "", fmt.Errorf("同步 plugins/ 失败: %w", err)
			}
			res.Plugins = ids
			if err := generatePresets(cfg, log); err != nil {
				return "", fmt.Errorf("生成 presets/ 失败: %w", err)
			}
		}
		detail := "manifest.json + SHA256SUMS"
		zipPath := ""
		if cfg.Zip && len(artifacts) > 0 {
			zipPath = filepath.Join(cfg.OutDir, fmt.Sprintf("ada-%s-%s-%s.zip", ver, cfg.GOOS, cfg.GOARCH))
			detail += " + " + filepath.Base(zipPath)
		}
		// 先把五段终态(打包段按成功预填)写进 manifest 再打 zip,
		// zip 内外 manifest 一致;zip 失败则整段失败,manifest 不作数。
		res.Stages = res.Stages[:0]
		for _, id := range stageOrder {
			ev := stages[id]
			if id == StagePackage {
				ev = StageEvent{ID: id, State: StageOK, Detail: detail}
			}
			res.Stages = append(res.Stages, ev)
		}
		if err := writeManifest(cfg, res); err != nil {
			return "", err
		}
		if zipPath != "" {
			if err := zipArtifacts(zipPath, cfg.OutDir, artifacts); err != nil {
				return "", fmt.Errorf("打包 zip 失败: %w", err)
			}
			res.ZipPath = zipPath
			log("zip " + zipPath)
		}
		return detail, nil
	}); err != nil {
		return nil, err
	}

	log("流水线完成")
	return res, nil
}

func runStep(root string, s step, log Logger) error {
	cmd := command("go", s.args...)
	cmd.Dir = filepath.Join(root, s.dir)
	cmd.Env = append(os.Environ(), s.env...)
	var buf bytes.Buffer
	w := &lineWriter{log: log, buf: &buf}
	cmd.Stdout = w
	cmd.Stderr = w
	if err := cmd.Run(); err != nil {
		w.flush()
		return err
	}
	w.flush()
	return nil
}

type lineWriter struct {
	log  Logger
	buf  *bytes.Buffer
	pend []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	// buf 只给需要在失败时附上完整输出的调用方；拉取/更新段只流式打日志，
	// 不传 buf，这里不能假定它一定存在。
	if w.buf != nil {
		w.buf.Write(p)
	}
	w.pend = append(w.pend, p...)
	for {
		i := bytes.IndexByte(w.pend, '\n')
		if i < 0 {
			break
		}
		w.log(strings.TrimRight(string(w.pend[:i]), "\r"))
		w.pend = w.pend[i+1:]
	}
	return len(p), nil
}

func (w *lineWriter) flush() {
	if len(w.pend) > 0 {
		w.log(string(w.pend))
		w.pend = nil
	}
}

// inspectArtifact 算大小/SHA256,并在二进制里检注入的版本/提交字符串。
func inspectArtifact(path, ver, commit string) (Artifact, error) {
	f, err := os.Open(path)
	if err != nil {
		return Artifact{}, err
	}
	defer f.Close()
	h := sha256.New()
	data, err := io.ReadAll(io.TeeReader(f, h))
	if err != nil {
		return Artifact{}, err
	}
	a := Artifact{
		Name:   filepath.Base(path),
		Path:   path,
		Size:   int64(len(data)),
		SHA256: hex.EncodeToString(h.Sum(nil)),
	}
	if ver != "" && bytes.Contains(data, []byte(ver)) {
		a.Version = ver
	}
	if commit != "" && bytes.Contains(data, []byte(commit)) {
		a.Commit = commit
	}
	return a, nil
}

// generatePresets 生成 presets/*.preset.json，与 package.ps1 共用同一生成器，
// 保证 ada_pack 打出的包自带可直接给桌面宿主使用的 rpc-release preset。
func generatePresets(cfg Config, log Logger) error {
	script := filepath.Join(cfg.Root, "ada_go", "scripts", "presets.ps1")
	if _, err := os.Stat(script); err != nil {
		return fmt.Errorf("缺少 preset 生成器 %s: %w", script, err)
	}
	tmp, err := os.MkdirTemp("", "ada-pack-builtins-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	dump := command("go", "run", "./scripts/tools/builtins-dump", "-out", tmp, "-source", "plugins")
	dump.Dir = filepath.Join(cfg.Root, "ada_go")
	var dumpBuf bytes.Buffer
	dump.Stdout, dump.Stderr = &dumpBuf, &dumpBuf
	if err := dump.Run(); err != nil {
		return fmt.Errorf("导出内置插件清单失败: %w: %s", err, strings.TrimSpace(dumpBuf.String()))
	}

	// preset 的 disable 列表含内置 Go 插件名，agent 加载时会校验 plugins/ 中是否存在；
	// ada_pack 的 plugins/ 默认只平铺 UI 插件，这里把 builtins 清单补齐（不覆盖已有 UI 目录）。
	pluginDir := filepath.Join(cfg.OutDir, "plugins")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		return err
	}
	builtins, err := os.ReadDir(tmp)
	if err != nil {
		return err
	}
	for _, e := range builtins {
		if !e.IsDir() {
			continue
		}
		dst := filepath.Join(pluginDir, e.Name())
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		if err := copyPluginDir(filepath.Join(tmp, e.Name()), dst); err != nil {
			return fmt.Errorf("补齐内置插件清单 %s: %w", e.Name(), err)
		}
	}
	// TS 插件也不在 builtins-dump 范围，按 package.ps1 口径补扫源码 kind=ts 的插件目录。
	sourcePlugins := filepath.Join(cfg.Root, "ada_go", "plugins")
	err = filepath.Walk(sourcePlugins, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || info.Name() != "plugin.json" {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var mf struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
		}
		if json.Unmarshal(raw, &mf) != nil || mf.Kind != "ts" {
			return nil
		}
		id := mf.ID
		if id == "" {
			id = filepath.Base(filepath.Dir(path))
		}
		dst := filepath.Join(pluginDir, id)
		if _, err := os.Stat(dst); err == nil {
			return nil
		}
		return copyPluginDir(filepath.Dir(path), dst)
	})
	if err != nil {
		return fmt.Errorf("补齐 TS 插件失败: %w", err)
	}

	shell, err := findPowerShell()
	if err != nil {
		log("警告: 未找到 PowerShell，跳过 presets/ 生成: " + err.Error())
		return nil
	}
	args := []string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", script,
		"-OutDir", filepath.Join(cfg.OutDir, "presets"),
		"-PluginsDir", filepath.Join(cfg.OutDir, "plugins"),
		"-BuiltinsDir", tmp, "-GOOS", cfg.GOOS}
	cmd := command(shell, args...)
	var buf bytes.Buffer
	w := &lineWriter{log: log, buf: &buf}
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Run(); err != nil {
		w.flush()
		return fmt.Errorf("presets.ps1 失败: %w: %s", err, strings.TrimSpace(buf.String()))
	}
	w.flush()
	log("presets/ 已生成（rpc-release 等 4 个发布 preset）")
	return nil
}

func findPowerShell() (string, error) {
	if runtime.GOOS == "windows" {
		for _, p := range []string{
			`C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`,
			`C:\Program Files\PowerShell\7\pwsh.exe`,
		} {
			if _, err := os.Stat(p); err == nil {
				return p, nil
			}
		}
	}
	for _, name := range []string{"powershell", "pwsh"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("未找到 powershell 或 pwsh")
}

func writeManifest(cfg Config, res *Result) error {
	manifest := map[string]any{
		"version": res.Version, "commit": res.Commit, "buildTime": res.BuildTime,
		"goos": cfg.GOOS, "goarch": cfg.GOARCH, "targets": cfg.Targets,
		"artifacts": res.Artifacts, "plugins": res.Plugins, "pluginsDir": "plugins",
		"presetsDir": "presets", "stages": res.Stages, "git": res.Git,
	}
	b, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(cfg.OutDir, "manifest.json"), append(b, '\n'), 0o644); err != nil {
		return err
	}
	var sb strings.Builder
	for _, a := range res.Artifacts {
		fmt.Fprintf(&sb, "%s  bin/%s\n", a.SHA256, a.Name)
	}
	return os.WriteFile(filepath.Join(cfg.OutDir, "SHA256SUMS"), []byte(sb.String()), 0o644)
}

func zipArtifacts(zipPath, outDir string, artifacts []Artifact) error {
	f, err := os.Create(zipPath)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for _, a := range artifacts {
		rel, err := filepath.Rel(outDir, a.Path)
		if err != nil {
			rel = filepath.Join("bin", a.Name)
		}
		w, err := zw.Create(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		data, err := os.ReadFile(a.Path)
		if err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
	// plugins/ 与 presets/ 配套及 .ada-base 锚点随 zip:解压即 bin+plugins+presets 齐全。
	for _, sub := range []string{"plugins", "presets"} {
		_ = filepath.Walk(filepath.Join(outDir, sub), func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(outDir, path)
			if err != nil {
				return nil
			}
			w, err := zw.Create(filepath.ToSlash(rel))
			if err != nil {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			_, err = w.Write(data)
			return err
		})
	}
	for _, extra := range []string{"manifest.json", "SHA256SUMS", ".ada-base"} {
		data, err := os.ReadFile(filepath.Join(outDir, extra))
		if err != nil {
			continue
		}
		w, err := zw.Create(extra)
		if err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
	return zw.Close()
}
