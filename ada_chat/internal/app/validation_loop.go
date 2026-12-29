package app

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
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
// 不发命令,宁可漏发现也不发可注入的命令。目录名以 - 开头时
// 引用救不了(cd "-P" 的 -P 仍是选项,无目录参数切 HOME 后
// 在 HOME 执行验证命令),故加 ./ 前缀写成路径(cd "./-P"),
// bash/cmd/PowerShell 都按目录处理不按选项处理。
func (c ValidationCommand) Line() string {
	if c.Dir == "" || c.Dir == "." {
		return c.Command
	}
	dir := c.Dir
	if strings.HasPrefix(dir, "-") {
		dir = "./" + dir
	}
	return `cd "` + dir + `" && ` + c.Command
}

// safeValidationDirName 报告子目录名能否安全进 cd 引用与
// preamble:控制字符(含换行/回车/制表)与双引号内仍有特殊
// 含义的字符一律拒绝;空格与 & ; | ( ) 等在双引号内是字面量,
// 引用后安全。
func safeValidationDirName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	latin, lookalike := false, false
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
		// 格式字符(bidi 覆盖/零宽/方向标记等 Cf 类)能让目录名
		// 在 preamble 里视觉伪装成另一模块,一律拒绝(批5)。
		if unicode.Is(unicode.Cf, r) {
			return false
		}
		switch r {
		case '"', '$', '`', '%', '!', '\\', '/':
			return false
		}
		if r < 0x80 && unicode.IsLetter(r) {
			latin = true
		}
		// 西里尔/希腊字母与拉丁字母同形混排(如 аda_chat 的
		// 西里尔 а)是视觉伪装;纯西里尔/希腊目录名不误伤。
		if unicode.Is(unicode.Cyrillic, r) || unicode.Is(unicode.Greek, r) {
			lookalike = true
		}
	}
	return !(latin && lookalike)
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
// 工作区内目录的子目录照扫,指向工作区外的符号链接不纳入
// 并明示——preamble 会要求模型运行发现到的命令,纳入外部
// 链接等于要求在外部项目里执行其 test/lint 脚本,越过用户
// 指定的工作区边界;无标记返回空,宿主不编造命令。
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
		// 根目录不可读:子模块全漏扫必须明示,不静默当无模块(批5)。
		disc.Notes = append(disc.Notes,
			"工作区根目录不可读,子目录验证命令未发现,其模块改动需自行确认验证方式")
		return disc
	}
	scanned, truncated, unsafe, unresolved := 0, 0, 0, 0
	var external []string
	rootResolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		if abs, absErr := filepath.Abs(dir); absErr == nil {
			rootResolved = abs
		} else {
			rootResolved = dir
		}
	}
	hiddenModules := 0
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			// 隐藏目录照例不扫,但带项目标记的隐藏模块漏发现要
			// 明示(.git 除外,它不是模块);无标记的隐藏目录
			// (.github/.vscode)不刷噪声(批5)。
			if name != ".git" && e.IsDir() && hasAnyValidationMarker(filepath.Join(dir, name)) {
				hiddenModules++
			}
			continue
		}
		if name == "node_modules" || name == "vendor" || name == "testdata" {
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
		// 指向工作区外的符号链接(含 junction 等重解析点:
		// 不看链接标记,直接比解析后路径是否还在根内)不
		// 纳入发现并明示,见函数注释;断链/不可解析的链接
		// 同样跳过明示,不静默。
		if resolved, err := filepath.EvalSymlinks(filepath.Join(dir, name)); err != nil {
			if e.Type()&os.ModeSymlink != 0 {
				unresolved++
				continue
			}
		} else if rel, relErr := filepath.Rel(rootResolved, resolved); relErr != nil ||
			rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			external = append(external, name)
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
	if len(external) > 0 {
		names := external
		if len(names) > 5 {
			names = names[:5]
		}
		disc.Notes = append(disc.Notes,
			"子目录 "+strings.Join(names, "、")+" 是指向工作区外的符号链接,未纳入验证命令发现:"+
				"运行其 test/lint 脚本等于执行工作区外项目代码,需在该项目内自行确认后运行,其模块改动需自行确认验证方式")
	}
	if unresolved > 0 {
		disc.Notes = append(disc.Notes,
			"另有 "+itoa(unresolved)+" 个子目录符号链接不可解析未发现验证命令,其模块改动需自行确认验证方式")
	}
	if hiddenModules > 0 {
		disc.Notes = append(disc.Notes,
			"另有 "+itoa(hiddenModules)+" 个隐藏子目录带项目标记未纳入验证命令发现(隐藏目录不扫),其模块改动需自行确认验证方式")
	}
	return disc
}

// validationMarkerNames 是发现认的全部标记文件名。
var validationMarkerNames = []string{
	"go.mod", "package.json", "Cargo.toml",
	"pyproject.toml", "pytest.ini", "setup.py", "Makefile",
}

// hasAnyValidationMarker 报告目录里有没有任一项目标记文件。
func hasAnyValidationMarker(dir string) bool {
	for _, name := range validationMarkerNames {
		if st, err := os.Stat(filepath.Join(dir, name)); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

// discoverValidationIn 发现单个目录(根或一层子目录)内的验证
// 命令;rel 是相对工作区根的目录(根为空串),进 Dir 与 Why。
// 标记文件存在但不可读/过大时返回说明,不静默当无命令。
func discoverValidationIn(dir, rel string) ([]ValidationCommand, []string) {
	why := func(marker string) string {
		if rel == "" {
			return marker
		}
		return rel + "/" + marker
	}
	var out []ValidationCommand
	var notes []string
	has := func(name string) bool {
		st, err := os.Stat(filepath.Join(dir, name))
		if err == nil && st.Mode().IsRegular() {
			return true
		}
		// 标记名存在却不是普通文件(目录/FIFO/断链/不可读):
		// 静默当无标记会漏发现且无从知晓,明示(批5)。
		if _, lerr := os.Lstat(filepath.Join(dir, name)); lerr == nil {
			notes = append(notes, why(name)+
				" 存在但不是可读的普通文件,未发现对应验证命令,改动该模块时自行确认")
		}
		return false
	}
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
	f, err := openMarkerFile(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	// 打开后再核类型与同一文件:防 stat 与 open 之间被换成
	// FIFO/设备(非阻塞打开不挂死)或另一普通文件(批5
	// TOCTOU);fd 钉住后内容不再被路径替换影响。
	if fst, err := f.Stat(); err != nil || !fst.Mode().IsRegular() ||
		!os.SameFile(st, fst) {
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
	b.WriteString("。只要本轮有文件写入,收尾前必须跑与改动范围相关的验证(可收窄到受影响包/目录);" +
		"已派发子代理的验证由子代理跑,主轮不要自己跑长验证占会话;主轮短任务直做且验证预期较长时" +
		"background_run 后台跑、不要 background_wait 在主轮等,先汇报结论并明示验证未完成结束本轮," +
		"完成结果回送后补报并回写 plan/契约;")
	if multiModule {
		b.WriteString("多模块只跑改动涉及的模块,各模块结局分别汇报,某模块失败不要被其它模块通过掩盖,修复后重跑该模块;")
	}
	b.WriteString("验证失败把输出当 observation 定位修复后重跑,不要带着失败收尾,也不要改测试迁就实现;" +
		"汇报验证段引用真实命令与结果。纯问答/只读分析无写入时不必跑。" + notes)
	return b.String()
}

// hasWrites 判断本轮是否有写入:成功的写入类工具,或 shell
// 真改了文件(含失败 shell 已发生的写入)都算。
func hasWrites(m *Message) bool {
	if m == nil {
		return false
	}
	for _, c := range m.Tools {
		if c == nil {
			continue
		}
		if c.State == ToolDone && isWriteTool(c) {
			return true
		}
		// 失败 shell 已发生的写入同样需要验证覆盖(批4)。
		if sw := shellWritesOf(c); len(sw.Files) > 0 || sw.Unknown {
			return true
		}
	}
	return false
}

// validationModule 取一次验证调用所属模块(结局按模块记录、
// 不互相覆盖的键):与 classifyValidation 同一份段跟踪
// (parseValidationCommand),有验证条目取首条归属,没有取
// 第一条非导航段的执行目录;归属不确定返回未知哨兵,不归
// 根冒充全仓。无工作区锚点时绝对路径保持绝对形态,不与
// 相对模块等价。
func validationModule(c *ToolCall) string {
	return validationModuleIn(c, "")
}

// validationModuleIn 同 validationModule,workspace 是工作区
// 锚点:锚点内的绝对路径归一成相对模块,锚点外保持绝对。
func validationModuleIn(c *ToolCall, workspace string) string {
	if c == nil {
		return "."
	}
	parsed := parseValidationCommand(c, workspace)
	if len(parsed.entries) > 0 {
		return parsed.entries[0].Module
	}
	if parsed.execDir.known {
		return parsed.execDir.module
	}
	return validationUnknownModule
}

// anchorModule 把模块键按工作区锚点归一:绝对路径落在锚点
// 内归一成相对模块(/repo/ada_chat + 锚点 /repo = ada_chat,
// 与相对写法等价);落在锚点外(/tmp/ada_chat、另一
// checkout)保持绝对,永不与本仓相对模块等价;相对路径逃出
// 根(../other)靠锚点解析成工作区外绝对。无锚点或锚点非
// 绝对时原样返回——绝对/相对后缀相同不算等价,宁可漏记。
func anchorModule(module, workspace string) string {
	if module == validationUnknownModule {
		return module
	}
	module = normalizeValidationModule(module)
	ws := normalizeValidationModule(workspace)
	if strings.TrimSpace(workspace) == "" || !isAbsModulePath(ws) {
		return module
	}
	if isAbsModulePath(module) {
		if rel, ok := relativeModulePath(ws, module); ok {
			return rel
		}
		return module
	}
	if module == ".." || strings.HasPrefix(module, "../") {
		return normalizeValidationModule(ws + "/" + module)
	}
	return module
}

// relativeModulePath 算 abs 相对 ws 的路径;abs 不在 ws 内
// 返回 ok=false。Windows 盘符段大小写不敏感,其余段大小写
// 敏感(POSIX 口径;大小写不敏感文件系统上写法不同只会
// 漏记不会误记)。
func relativeModulePath(ws, abs string) (string, bool) {
	wsParts := strings.Split(strings.Trim(ws, "/"), "/")
	absParts := strings.Split(strings.Trim(abs, "/"), "/")
	if ws == "/" {
		wsParts = nil
	}
	if len(absParts) < len(wsParts) {
		return "", false
	}
	for i, p := range wsParts {
		if strings.HasSuffix(p, ":") {
			if !strings.EqualFold(p, absParts[i]) {
				return "", false
			}
			continue
		}
		if p != absParts[i] {
			return "", false
		}
	}
	rel := strings.Join(absParts[len(wsParts):], "/")
	if rel == "" {
		return ".", true
	}
	return rel, true
}

// anchorFilePath 把改动文件路径按锚点归一,与作用域前缀同
// 口径比较:锚点内绝对文件归一相对,锚点外保持绝对(本仓
// 相对作用域覆盖不了它),相对文件原样规范化。
func anchorFilePath(file, workspace string) string {
	return anchorModule(strings.TrimSpace(file), workspace)
}

// prefixArgOf 取包管理器的目录参数:--prefix <dir> /
// --prefix=<dir> / -C <dir> / --dir <dir> / --dir=<dir> /
// --cwd <dir>(yarn/bun)。
func prefixArgOf(args []string) string {
	for i, a := range args {
		switch {
		case a == "--prefix" || a == "-C" || a == "--dir" || a == "--cwd":
			if i+1 < len(args) {
				return args[i+1]
			}
		case strings.HasPrefix(a, "--prefix="):
			return strings.TrimPrefix(a, "--prefix=")
		case strings.HasPrefix(a, "--dir="):
			return strings.TrimPrefix(a, "--dir=")
		case strings.HasPrefix(a, "--cwd="):
			return strings.TrimPrefix(a, "--cwd=")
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

// modulesEquivalent 判定两个模块键是不是同一模块:只认
// 规范化后相等。绝对/相对后缀相同(/tmp/ada_chat 与
// ada_chat)不算等价——那可能是另一 checkout 或临时副本,
// 其通过不能清本仓失败;同一模块的两种写法靠工作区锚点
// 归一后相等(anchorModule)。未知哨兵与任何模块(包括
// 另一个未知)都不等价。根模块 "." 只与自身等价,根通过
// 不清子模块失败。
func modulesEquivalent(a, b string) bool {
	if a == validationUnknownModule || b == validationUnknownModule {
		return false
	}
	return normalizeValidationModule(a) == normalizeValidationModule(b)
}

// modulesEquivalentIn 先按工作区锚点归一再判等价。
func modulesEquivalentIn(a, b, workspace string) bool {
	return modulesEquivalent(anchorModule(a, workspace), anchorModule(b, workspace))
}
