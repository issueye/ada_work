package app

import (
	"io"
	"os"
	"path"
	"strings"
)

// 本文件只留验证判定侧辅助(下沉批C):验证命令发现与
// 【验证闭环】说明已迁 policy/validation-guide 插件
// (扫描经 seam/fs,模板/净化/文案在 platform/validation
// 共享库与两侧分类对账);verified 判定权不下放——模块
// 归属/锚点归一/等价判定与 validation_classify 的严格
// 分类仍在宿主,汇报与契约核对只认宿主观察到的验证。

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

// readMarkerFile 限量读标记文件:非普通文件(目录/FIFO/设备)
// 或超限返回 ok=false。判定侧读 go.mod module 声明用
// (validation_classify goModulePath);发现侧同口径防御在
// fs-local provider(非普通文件不打开)。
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
