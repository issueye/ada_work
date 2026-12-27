package app

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// ValidationCommand 是宿主从项目标记文件发现的一条验证命令。
// 安全边界:命令只能来自固定白名单模板(按语言/工具),仓库内容
// 只能决定「有没有这类项目」,不能注入任意命令——package.json
// 只认 test/lint/typecheck 三个固定脚本名,Makefile 只认 test 目标
// 存在与否,命令文本恒为宿主写死的模板。Dir 是命令的工作目录
// (相对工作区根;空=根目录本身),多模块仓库每模块一条带目录。
type ValidationCommand struct {
	Command string
	Why     string
	Dir     string
}

// Line 是给模型看的可直接执行的命令:子模块带 cd 前缀,根模块
// 原样。目录名虽来自宿主扫描,但子目录名本身是仓库内容:含空格/
// &/;/| 等字符时未引用拼接会变成命令注入(含换行还会注入
// preamble 行),故目录名恒双引号引用,且发现侧拒绝含控制字符
// 与引号内仍会展开的字符(" $ ` % ! \\)的子目录——这类模块
// 不发命令,宁可漏发现也不发可注入的命令。
func (c ValidationCommand) Line() string {
	if c.Dir == "" || c.Dir == "." {
		return c.Command
	}
	return `cd "` + c.Dir + `" && ` + c.Command
}

// safeValidationDirName 报告子目录名能否安全进 cd 引用与
// preamble:控制字符(含换行/回车/制表)与双引号内仍有特殊
// 含义的字符一律拒绝;空格与 & ; | ( ) 等在双引号内是字面量,
// 引用后安全。
func safeValidationDirName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
		switch r {
		case '"', '$', '`', '%', '!', '\\', '/':
			return false
		}
	}
	return true
}

// validationScanSubdirCap 是一层子目录扫描上限(与 AGENTS nested
// 同深度:根+一层);超限只扫排序靠前的,防巨型目录树拖慢接活。
// 超限/跳过必须明示进 preamble,不静默漏模块。
const validationScanSubdirCap = 64

// validationDiscovery 是一次发现的结果:命令 + 明示说明
// (超扫描上限、危险目录名跳过、标记文件不可读等漏发现)。
type validationDiscovery struct {
	Commands []ValidationCommand
	Notes    []string
}

// DiscoverValidationCommands 按标记文件发现验证命令:工作区根
// + 一层子目录(多模块仓库每模块各一份,命令带工作目录)。
// 跳过隐藏目录与 node_modules/vendor/testdata;符号链接到
// 目录的子目录照扫(链接名进 cd 命令,目标在工作区外也只
// 读标记文件不执行其内容);无标记返回空,宿主不编造命令。
// 根在前、子目录按名排序,结果确定。
func DiscoverValidationCommands(dir string) []ValidationCommand {
	return discoverValidation(dir).Commands
}

func discoverValidation(dir string) validationDiscovery {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return validationDiscovery{}
	}
	var disc validationDiscovery
	cmds, notes := discoverValidationIn(dir, "")
	disc.Commands = append(disc.Commands, cmds...)
	disc.Notes = append(disc.Notes, notes...)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return disc
	}
	scanned, truncated, unsafe := 0, 0, 0
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") ||
			name == "node_modules" || name == "vendor" || name == "testdata" {
			continue
		}
		isDir := e.IsDir()
		if !isDir && e.Type()&os.ModeSymlink != 0 {
			// 符号链接子目录:跟随 stat 判定,链接到目录照扫,
			// 断链/链接到文件跳过。
			if st, err := os.Stat(filepath.Join(dir, name)); err == nil && st.IsDir() {
				isDir = true
			}
		}
		if !isDir {
			continue
		}
		if !safeValidationDirName(name) {
			// 危险目录名(控制字符/换行/展开字符)不发现命令:
			// 它进 preamble 与 cd 命令都是注入面,漏发现明示
			// 也比发可注入命令安全。
			unsafe++
			continue
		}
		if scanned >= validationScanSubdirCap {
			truncated++
			continue
		}
		scanned++
		cmds, notes := discoverValidationIn(filepath.Join(dir, name), name)
		disc.Commands = append(disc.Commands, cmds...)
		disc.Notes = append(disc.Notes, notes...)
	}
	if truncated > 0 {
		disc.Notes = append(disc.Notes,
			"另有 "+itoa(truncated)+" 个子目录超出扫描上限（只扫排序前 "+
				itoa(validationScanSubdirCap)+" 个）未发现验证命令,其模块改动需自行确认验证方式")
	}
	if unsafe > 0 {
		disc.Notes = append(disc.Notes,
			"另有 "+itoa(unsafe)+" 个子目录名含不安全字符未发现验证命令（防命令注入）,其模块改动需自行确认验证方式")
	}
	return disc
}

// discoverValidationIn 发现单个目录(根或一层子目录)内的验证
// 命令;rel 是相对工作区根的目录(根为空串),进 Dir 与 Why。
// 标记文件存在但不可读/过大时返回说明,不静默当无命令。
func discoverValidationIn(dir, rel string) ([]ValidationCommand, []string) {
	has := func(name string) bool {
		st, err := os.Stat(filepath.Join(dir, name))
		return err == nil && !st.IsDir()
	}
	why := func(marker string) string {
		if rel == "" {
			return marker
		}
		return rel + "/" + marker
	}
	var out []ValidationCommand
	var notes []string
	if has("go.mod") {
		out = append(out,
			ValidationCommand{"go vet ./...", why("go.mod"), rel},
			ValidationCommand{"go test ./...", why("go.mod"), rel})
	}
	if has("package.json") {
		scripts, ok := packageScripts(filepath.Join(dir, "package.json"))
		if !ok {
			notes = append(notes, why("package.json")+
				" 存在但过大/不可读/解析失败,未发现 npm 验证命令,改动该模块时自行确认")
		} else {
			for _, name := range []string{"typecheck", "lint", "test"} {
				if strings.TrimSpace(scripts[name]) != "" {
					out = append(out, ValidationCommand{"npm run " + name, why("package.json scripts." + name), rel})
				}
			}
		}
	}
	if has("Cargo.toml") {
		out = append(out, ValidationCommand{"cargo test", why("Cargo.toml"), rel})
	}
	if has("pyproject.toml") || has("pytest.ini") || has("setup.py") {
		out = append(out, ValidationCommand{"python -m pytest -q", why("Python 项目标记"), rel})
	}
	if has("Makefile") {
		hasTest, ok := makefileHasTest(filepath.Join(dir, "Makefile"))
		if !ok {
			notes = append(notes, why("Makefile")+
				" 存在但过大/不可读,未确认 test 目标,改动该模块时自行确认")
		} else if hasTest {
			out = append(out, ValidationCommand{"make test", why("Makefile test 目标"), rel})
		}
	}
	return out, notes
}

// 标记文件读取上限:仓库内容不可信,package.json/Makefile
// 可能是巨型文件、FIFO、设备文件或指向 /dev/zero 的符号
// 链接——只读普通文件且限量,超限明示未解析,不整读进内存
// 也不阻塞在 FIFO 上。
const (
	packageJSONMaxBytes = 1 << 20
	makefileMaxBytes    = 256 << 10
)

// readMarkerFile 限量读标记文件:非普通文件(目录/FIFO/设备)
// 或超限返回 ok=false。
func readMarkerFile(path string, maxBytes int64) ([]byte, bool) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxBytes {
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	// 打开后再核一次类型:防 stat 与 open 之间被换成 FIFO/设备。
	if fst, err := f.Stat(); err != nil || !fst.Mode().IsRegular() {
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || int64(len(raw)) > maxBytes {
		return nil, false
	}
	return raw, true
}

func packageScripts(path string) (map[string]string, bool) {
	raw, ok := readMarkerFile(path, packageJSONMaxBytes)
	if !ok {
		return nil, false
	}
	var doc struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return nil, false
	}
	return doc.Scripts, true
}

func makefileHasTest(path string) (bool, bool) {
	raw, ok := readMarkerFile(path, makefileMaxBytes)
	if !ok {
		return false, false
	}
	sc := bufio.NewScanner(strings.NewReader(string(raw)))
	sc.Buffer(make([]byte, 0, 64<<10), 64<<10)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "test:") || strings.HasPrefix(line, "test :") {
			return true, true
		}
	}
	return false, true
}

// validationPreamble 把验证闭环要求拼进机器人模式上下文:有写入
// 必须跑发现到的验证命令,失败把输出当 observation 修复再跑,
// 汇报验证段引用真实命令与结果。无发现命令时只要求明示。
func validationPreamble(dir string) string {
	disc := discoverValidation(dir)
	cmds := disc.Commands
	notes := ""
	if len(disc.Notes) > 0 {
		notes = "注意:" + strings.Join(disc.Notes, ";") + "。"
	}
	if len(cmds) == 0 {
		return "\n【验证闭环】工作区根及一层子目录未发现标准验证命令:有写入时自己找项目既有验证方式跑一遍;" +
			"确实没有可跑的验证,在汇报风险段明示「无验证记录」及原因,不要冒充已验证。" + notes
	}
	var b strings.Builder
	b.WriteString("\n【验证闭环】本项目验证命令(宿主按标记文件发现,子模块命令已带工作目录):")
	multiModule := false
	for i, c := range cmds {
		if i > 0 {
			b.WriteString(";")
		}
		b.WriteString(c.Line())
		if c.Dir != "" {
			multiModule = true
		}
	}
	b.WriteString("。只要本轮有文件写入,收尾前必须跑与改动范围相关的验证(可收窄到受影响包/目录,全量太慢时后台跑并等结果);")
	if multiModule {
		b.WriteString("多模块只跑改动涉及的模块,各模块结局分别汇报,某模块失败不要被其它模块通过掩盖,修复后重跑该模块;")
	}
	b.WriteString("验证失败把输出当 observation 定位修复后重跑,不要带着失败收尾,也不要改测试迁就实现;" +
		"汇报验证段引用真实命令与结果。纯问答/只读分析无写入时不必跑。" + notes)
	return b.String()
}

// hasWrites 判断本轮是否有成功的写入:写入类工具或 shell
// 真改了文件都算,不只统计写入工具。
func hasWrites(m *Message) bool {
	if m == nil {
		return false
	}
	for _, c := range m.Tools {
		if c == nil || c.State != ToolDone {
			continue
		}
		if isWriteTool(c) {
			return true
		}
		if sw := shellWritesOf(c); len(sw.Files) > 0 || sw.Unknown {
			return true
		}
	}
	return false
}

// validationModule 取一次验证调用所属模块(结局按模块记录、
// 不互相覆盖的键),按真实执行目录逐层叠加规范化:
//   - 基准是工具参数工作目录(cwd/workdir/dir),没有则根 "." ;
//   - 命令开头连续 cd 段相对基准逐层进入(cd a && cd b = a/b,
//     cd .. 回上一层),不再只认首个 cd、也不被 cwd 吞掉;
//   - npm/pnpm/yarn/bun 的 --prefix/--prefix=/ -C/--dir
//     相对当前目录叠加(cwd=web + --prefix sub = web/sub)。
//
// 绝对路径与相对路径的等价在结局收敛时按后缀判定
// (modulesEquivalent),键本身保留规范化后的原形态。
func validationModule(c *ToolCall) string {
	if c == nil {
		return "."
	}
	module := "."
	if args := toolArgsMap(c); args != nil {
		if d := argString(args, "cwd", "workdir", "workingDir", "dir"); d != "" {
			module = normalizeValidationModule(d)
		}
	}
	segments, _ := splitShellSegments(shellCommandText(c))
	for _, seg := range segments {
		tokens := seg
		for len(tokens) > 0 && isEnvAssignment(tokens[0]) {
			tokens = tokens[1:]
		}
		if len(tokens) == 0 {
			continue
		}
		prog := shellProgramName(tokens[0])
		if prog == "cd" {
			args := tokens[1:]
			if len(args) > 0 && strings.EqualFold(args[0], "/d") {
				args = args[1:]
			}
			if len(args) > 0 {
				module = joinValidationModule(module, args[0])
			}
			continue
		}
		if prog == "npm" || prog == "pnpm" || prog == "yarn" || prog == "bun" {
			if prefix := prefixArgOf(tokens[1:]); prefix != "" {
				module = joinValidationModule(module, prefix)
			}
		}
		break // 第一个非 cd 段就是执行段,之后的 cd 不算本调用目录
	}
	return module
}

// prefixArgOf 取包管理器的目录参数:--prefix <dir> /
// --prefix=<dir> / -C <dir> / --dir <dir> / --dir=<dir>。
func prefixArgOf(args []string) string {
	for i, a := range args {
		switch {
		case a == "--prefix" || a == "-C" || a == "--dir":
			if i+1 < len(args) {
				return args[i+1]
			}
		case strings.HasPrefix(a, "--prefix="):
			return strings.TrimPrefix(a, "--prefix=")
		case strings.HasPrefix(a, "--dir="):
			return strings.TrimPrefix(a, "--dir=")
		}
	}
	return ""
}

// joinValidationModule 把 child 目录叠到 base 上:child 绝对
// 路径直接认它,相对路径逐层拼并消解 ./ 与 ../。
func joinValidationModule(base, child string) string {
	child = normalizeValidationModule(child)
	if child == "." {
		return base
	}
	if isAbsModulePath(child) || base == "." {
		return child
	}
	return normalizeValidationModule(base + "/" + child)
}

// isAbsModulePath 认 POSIX 绝对与 Windows 盘符绝对路径。
func isAbsModulePath(d string) bool {
	if strings.HasPrefix(d, "/") {
		return true
	}
	return len(d) >= 3 && d[1] == ':' && d[2] == '/' &&
		((d[0] >= 'a' && d[0] <= 'z') || (d[0] >= 'A' && d[0] <= 'Z'))
}

// normalizeValidationModule 归一模块键:去引号、反斜杠转
// 正斜杠、path.Clean 消解 ./、../、重复斜杠与尾斜杠;
// 空与 "." 都归根模块 "."。Windows 盘符保留(C:/a/b)。
func normalizeValidationModule(d string) string {
	d = strings.Trim(strings.TrimSpace(d), `"'`)
	d = strings.ReplaceAll(d, "\\", "/")
	if d == "" {
		return "."
	}
	drive := ""
	if len(d) >= 2 && d[1] == ':' &&
		((d[0] >= 'a' && d[0] <= 'z') || (d[0] >= 'A' && d[0] <= 'Z')) {
		drive, d = d[:2], d[2:]
		if d == "" {
			d = "/"
		}
	}
	cleaned := path.Clean(d)
	if drive != "" {
		if !strings.HasPrefix(cleaned, "/") {
			cleaned = "/" + cleaned
		}
		return drive + cleaned
	}
	return cleaned
}

// modulesEquivalent 判定两个模块键是不是同一模块:规范化
// 后相等,或一绝对一相对且绝对路径以相对路径为后缀段
// (同一会话同一工作区内 /repo/ada_chat 与 ada_chat 是
// 同一模块,失败与重跑通过不能因写法不同对不上)。根
// 模块 "." 不与任何绝对路径等价——根通过不清子模块失败。
func modulesEquivalent(a, b string) bool {
	a, b = normalizeValidationModule(a), normalizeValidationModule(b)
	if a == b {
		return true
	}
	if a == "." || b == "." {
		return false
	}
	abs, rel := a, b
	if !isAbsModulePath(abs) {
		abs, rel = b, a
	}
	if !isAbsModulePath(abs) || isAbsModulePath(rel) {
		return false
	}
	return strings.HasSuffix(abs, "/"+rel)
}
