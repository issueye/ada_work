package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// ValidationCommand 是宿主从项目标记文件发现的一条验证命令。
// 安全边界:命令只能来自固定白名单模板(按语言/工具),仓库内容
// 只能决定「有没有这类项目」,不能注入任意命令——package.json
// 只认 test/lint/typecheck 三个固定脚本名,Makefile 只认 test 目标
// 存在与否,命令文本恒为宿主写死的模板。
type ValidationCommand struct {
	Command string
	Why     string
}

// DiscoverValidationCommands 按工作区根标记文件发现验证命令。
// 只看根目录一层(多模块仓库由模型按改动范围收窄到子目录跑);
// 无标记返回空,宿主不编造命令。
func DiscoverValidationCommands(dir string) []ValidationCommand {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil
	}
	has := func(name string) bool {
		st, err := os.Stat(filepath.Join(dir, name))
		return err == nil && !st.IsDir()
	}
	var out []ValidationCommand
	if has("go.mod") {
		out = append(out,
			ValidationCommand{"go vet ./...", "go.mod"},
			ValidationCommand{"go test ./...", "go.mod"})
	}
	if has("package.json") {
		if scripts := packageScripts(filepath.Join(dir, "package.json")); scripts != nil {
			for _, name := range []string{"typecheck", "lint", "test"} {
				if strings.TrimSpace(scripts[name]) != "" {
					out = append(out, ValidationCommand{"npm run " + name, "package.json scripts." + name})
				}
			}
		}
	}
	if has("Cargo.toml") {
		out = append(out, ValidationCommand{"cargo test", "Cargo.toml"})
	}
	if has("pyproject.toml") || has("pytest.ini") || has("setup.py") {
		out = append(out, ValidationCommand{"python -m pytest -q", "Python 项目标记"})
	}
	if has("Makefile") && makefileHasTest(filepath.Join(dir, "Makefile")) {
		out = append(out, ValidationCommand{"make test", "Makefile test 目标"})
	}
	return out
}

func packageScripts(path string) map[string]string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	return doc.Scripts
}

func makefileHasTest(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "test:") || strings.HasPrefix(line, "test :") {
			return true
		}
	}
	return false
}

// validationPreamble 把验证闭环要求拼进机器人模式上下文:有写入
// 必须跑发现到的验证命令,失败把输出当 observation 修复再跑,
// 汇报验证段引用真实命令与结果。无发现命令时只要求明示。
func validationPreamble(dir string) string {
	cmds := DiscoverValidationCommands(dir)
	if len(cmds) == 0 {
		return "\n【验证闭环】工作区根未发现标准验证命令:有写入时自己找项目既有验证方式跑一遍;" +
			"确实没有可跑的验证,在汇报风险段明示「无验证记录」及原因,不要冒充已验证。"
	}
	var b strings.Builder
	b.WriteString("\n【验证闭环】本项目验证命令(宿主按标记文件发现):")
	for i, c := range cmds {
		if i > 0 {
			b.WriteString(";")
		}
		b.WriteString(c.Command)
	}
	b.WriteString("。只要本轮有文件写入,收尾前必须跑与改动范围相关的验证(可收窄到受影响包/目录,全量太慢时后台跑并等结果);" +
		"验证失败把输出当 observation 定位修复后重跑,不要带着失败收尾,也不要改测试迁就实现;" +
		"汇报验证段引用真实命令与结果。纯问答/只读分析无写入时不必跑。")
	return b.String()
}

// hasWrites 判断本轮是否有成功的写入类工具。
func hasWrites(m *Message) bool {
	if m == nil {
		return false
	}
	for _, c := range m.Tools {
		if c != nil && writeToolNames[strings.ToLower(c.Name)] && c.State == ToolDone {
			return true
		}
	}
	return false
}
