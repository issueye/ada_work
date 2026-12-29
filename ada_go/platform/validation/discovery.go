package validation

import (
	"bufio"
	"encoding/json"
	"strconv"
	"strings"
	"unicode"
)

// 本文件是验证命令「发现 + 说明」的共享口径(下沉批C):
// 原桌面宿主 validation_loop.go 的标记文件发现与
// 【验证闭环】preamble 迁 policy/validation-guide 插件,
// 模板/目录名净化/说明文案放共享分类库,与本包严格分类
// (StrictScopes,completion-audit 用)及宿主判定
// (ada_chat validation_classify,verified 判定权仍在宿主)
// 同源对账:发现发出的每条命令模板必须被两侧分类都认作
// 验证(见 discovery_test 与宿主等价测试),任一侧改口径
// 漂移即红。扫描本身(列目录/读标记)由插件经 seam/fs
// 做,本文件不碰文件系统、不判 verified。

// Command 是按项目标记文件发现的一条验证命令。安全边界:
// 命令只能来自固定白名单模板(按语言/工具),仓库内容只能
// 决定「有没有这类项目」,不能注入任意命令——package.json
// 只认 test/lint/typecheck 三个固定脚本名,Makefile 只认
// test 目标存在与否,命令文本恒为写死的模板。Dir 是命令
// 的工作目录(相对工作区根;空=根目录本身),多模块仓库
// 每模块一条带目录。
type Command struct {
	Command string
	Why     string
	Dir     string
}

// Line 是给模型看的可直接执行的命令:子模块带 cd 前缀,根
// 模块原样。目录名虽来自扫描,但子目录名本身是仓库内容:
// 含空格/&/;/| 等字符时未引用拼接会变成命令注入(含换行
// 还会注入说明行),故目录名恒双引号引用,且发现侧拒绝含
// 控制字符与引号内仍会展开的字符(" $ ` % ! \)的子目录
// ——这类模块不发命令,宁可漏发现也不发可注入的命令。
// 目录名以 - 开头时引用救不了(cd "-P" 的 -P 仍是选项,
// 无目录参数切 HOME 后在 HOME 执行验证命令),故加 ./
// 前缀写成路径(cd "./-P"),bash/cmd/PowerShell 都按目录
// 处理不按选项处理。
func (c Command) Line() string {
	if c.Dir == "" || c.Dir == "." {
		return c.Command
	}
	dir := c.Dir
	if strings.HasPrefix(dir, "-") {
		dir = "./" + dir
	}
	return `cd "` + dir + `" && ` + c.Command
}

// SafeDirName 报告子目录名能否安全进 cd 引用与说明文本:
// 控制字符(含换行/回车/制表)与双引号内仍有特殊含义的
// 字符一律拒绝;空格与 & ; | ( ) 等在双引号内是字面量,
// 引用后安全。
func SafeDirName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	latin, lookalike := false, false
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
		// 格式字符(bidi 覆盖/零宽/方向标记等 Cf 类)能让目录名
		// 在说明里视觉伪装成另一模块,一律拒绝(批5)。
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

// MarkerNames 是发现认的全部标记文件名(根+一层子目录)。
var MarkerNames = []string{
	"go.mod", "package.json", "Cargo.toml",
	"pyproject.toml", "pytest.ini", "setup.py", "Makefile",
}

// Discovery 是一次发现的结果:命令 + 明示说明(超扫描
// 上限、危险目录名跳过、标记文件不可读等漏发现)。
type Discovery struct {
	Commands []Command
	Notes    []string
}

// ScanSubdirCap 是一层子目录扫描上限(与 AGENTS nested 同
// 深度:根+一层);超限只扫排序靠前的,防巨型目录树拖慢
// 接活。超限/跳过必须明示进说明,不静默漏模块。
const ScanSubdirCap = 64

// 标记文件读取上限:仓库内容不可信,package.json/Makefile
// 可能是巨型文件、FIFO、设备文件或指向 /dev/zero 的符号
// 链接——只读普通文件且限量,超限明示未解析。
const (
	PackageJSONMaxBytes = 1 << 20
	MakefileMaxBytes    = 256 << 10
)

// Templates 是发现能发出的全部命令模板(根形态):分类
// 对账的单一清单,新增模板先加这里再让发现引用。
var Templates = []string{
	"go vet ./...",
	"go test ./...",
	"npm run typecheck",
	"npm run lint",
	"npm run test",
	"cargo test",
	"python -m pytest -q",
	"make test",
}

// GuideText 把验证闭环要求拼成说明文本:有写入必须跑发现
// 到的验证命令,失败把输出当 observation 修复再跑,汇报
// 验证段引用真实命令与结果。无发现命令时只要求明示。
// 文案与原宿主 validationPreamble 逐字一致(去掉 preamble
// 段自带的前导换行,尾注入段不需要)。
func GuideText(disc Discovery) string {
	cmds := disc.Commands
	notes := ""
	if len(disc.Notes) > 0 {
		notes = "注意:" + strings.Join(disc.Notes, ";") + "。"
	}
	if len(cmds) == 0 {
		return "【验证闭环】工作区根及一层子目录未发现标准验证命令:有写入时自己找项目既有验证方式跑一遍;" +
			"确实没有可跑的验证,在汇报风险段明示「无验证记录」及原因,不要冒充已验证。" + notes
	}
	var b strings.Builder
	b.WriteString("【验证闭环】本项目验证命令(宿主按标记文件发现,子模块命令已带工作目录):")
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

// Note 拼一条漏发现明示(发现侧共用措辞,防各写一份漂移)。
func NoteTruncated(n int) string {
	return "另有 " + strconv.Itoa(n) + " 个子目录超出扫描上限（只扫排序前 " +
		strconv.Itoa(ScanSubdirCap) + " 个）未发现验证命令,其模块改动需自行确认验证方式"
}

func NoteUnsafeDir(n int) string {
	return "另有 " + strconv.Itoa(n) + " 个子目录名含不安全字符未发现验证命令（防命令注入）,其模块改动需自行确认验证方式"
}

func NoteExternalLinks(names []string) string {
	if len(names) > 5 {
		names = names[:5]
	}
	return "子目录 " + strings.Join(names, "、") + " 是指向工作区外的符号链接,未纳入验证命令发现:" +
		"运行其 test/lint 脚本等于执行工作区外项目代码,需在该项目内自行确认后运行,其模块改动需自行确认验证方式"
}

func NoteUnresolvedLinks(n int) string {
	return "另有 " + strconv.Itoa(n) + " 个子目录符号链接不可解析未发现验证命令,其模块改动需自行确认验证方式"
}

func NoteHiddenModules(n int) string {
	return "另有 " + strconv.Itoa(n) + " 个隐藏子目录带项目标记未纳入验证命令发现(隐藏目录不扫),其模块改动需自行确认验证方式"
}

const NoteRootUnreadable = "工作区根目录不可读,子目录验证命令未发现,其模块改动需自行确认验证方式"

// ParsePackageScripts 解析 package.json 的 scripts 表:
// 只认固定脚本名由调用方取,脚本内容永不进命令文本。
func ParsePackageScripts(raw []byte) (map[string]string, bool) {
	var doc struct {
		Scripts map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, false
	}
	return doc.Scripts, true
}

// MakefileHasTest 报告 Makefile 是否有 test 目标(行首
// test: 或 test :);只认存在与否,命令恒为 make test。
func MakefileHasTest(raw []byte) bool {
	sc := bufio.NewScanner(strings.NewReader(string(raw)))
	sc.Buffer(make([]byte, 0, 64<<10), 64<<10)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "test:") || strings.HasPrefix(line, "test :") {
			return true
		}
	}
	return false
}

const NoteRootTruncated = "工作区根目录条目过多,子目录验证命令发现不完整,其模块改动需自行确认验证方式"
