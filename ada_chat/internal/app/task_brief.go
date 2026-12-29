package app

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// TaskBrief 是机器人模式接活时生成的任务契约（批 A）：目标、交付物、
// 验收、边界、需拍板项。先回复基于它确认，plan 步骤用 briefRefs 关联
// 它的条目 id（D1/A1…），subagent 派单带相关条目与预期产出，汇报逐项
// 核对。契约随本轮 Message 落盘，旧会话没有契约时汇报退回四段口径。
// AGENT 模式不强制契约（不生成），延续全展开对话。
type TaskBrief struct {
	Goal string `json:"goal"`
	// Kind 是接活分类 change/analysis/answer（批 D）：长任务（change/
	// analysis）建任务工作台，纯答复不建。旧数据为空，按长任务处理。
	Kind         string      `json:"kind,omitempty"`
	Deliverables []BriefItem `json:"deliverables,omitempty"`
	Acceptance   []BriefItem `json:"acceptance,omitempty"`
	Boundaries   []string    `json:"boundaries,omitempty"`
	// Decisions 是需用户拍板项：没有就不展示，执行中遇到取舍照常 ask_user。
	Decisions []string `json:"decisions,omitempty"`
	// Amendments 是契约修订留痕(批 G,append-only):模型经
	// brief_amend 只能新增条目或以新条目 supersede 旧条目,已有
	// 条目永不删改——防执行中降验收门槛自证。被拒的修订尝试也
	// 记在这里(Rejected 非空),汇报明示,不静默吞掉。
	Amendments []BriefAmendment `json:"amendments,omitempty"`
}

// BriefAmendment 是一条契约修订记录。ID 是宿主分配的新条目 id
// (模型不能自选/复用 id);Supersedes 非空表示新条目取代该旧
// 条目(旧条目保留原文并标 SupersededBy,核对口径以新条目为
// 准并在汇报明示);RunID 是修订发生的宿主轮次消息 id,汇报
// 只把本轮修订标为「本轮修订」,续跑轮次不重复冒充新修订。
type BriefAmendment struct {
	ID         string `json:"id,omitempty"`
	Section    string `json:"section"` // deliverable | acceptance
	Text       string `json:"text"`
	Supersedes string `json:"supersedes,omitempty"`
	Reason     string `json:"reason"`
	RunID      int    `json:"runId,omitempty"`
	// Rejected 非空表示宿主拒绝了这条修订(原因在此),契约条目
	// 未变;留痕进汇报风险,模型不能靠反复试探静默改口径。
	Rejected string `json:"rejected,omitempty"`
}

// 契约修订的段名与上限:条目文本/原因限长,每段条目总数封顶
// (与模式感知投影 briefItemsMax 同数,投影不截掉最新修订)。
const (
	BriefSectionDeliverable = "deliverable"
	BriefSectionAcceptance  = "acceptance"
	briefAmendTextMaxRunes  = 200
	briefSectionItemsMax    = 16
)

// BriefItem 是契约里可核对的一条：ID 稳定（D1…/A1…），plan 的
// briefRefs 与汇报核对都引用它，结论可追溯到条目。
type BriefItem struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	// Kind 是条目的结构化类别(批 4):汇报核对据此判定,不再靠中文
	// 文案子串匹配模板(改措辞不再静默失效)。取值见 BriefItem* 常量;
	// 空=旧数据/自定义条目,核对时按 legacyBriefItemKind 精确模板
	// 推导,推导不出按 custom 处理(只认 plan 关联,不猜)。
	Kind string `json:"kind,omitempty"`
	// SupersededBy 非空表示本条已被修订取代(批 G):原文保留
	// 留痕,汇报核对不再按本条判定,口径以 SupersededBy 条目
	// 为准并明示,不计入完成/未完成。
	SupersededBy string `json:"supersededBy,omitempty"`
}

// 契约条目类别(核对口径,不是主题分类):change 改动落盘(宿主以
// 改动文件客观核对)/ validation 验证(以按模块记录的验证结局核对)/
// conclusion 结论答复(以汇报结论段核对)/ disclosure 未完成与
// 风险明示(以本汇报段落核对)/ custom 只认关联 plan 步证据
// (覆盖目标/结论有据这类宿主无法客观判定的验收条目与用户明说的
// 验收要求都归此类,不因有改动/有结论就自报达成)。
const (
	BriefItemChange     = "change"
	BriefItemValidation = "validation"
	BriefItemConclusion = "conclusion"
	BriefItemDisclosure = "disclosure"
	BriefItemCustom     = "custom"
)

// legacyBriefItemKind 是旧契约(无 Kind 字段)的缺省推导:只认宿主
// 模板条目的精确文案,不做子串猜测;自定义条目推导不出返回 custom。
// 新契约一律带 Kind,本表只服务旧数据,模板文案改动不影响新数据。
func legacyBriefItemKind(text string) string {
	switch strings.TrimSpace(text) {
	case "完成目标对应的改动并落盘":
		return BriefItemChange
	case "验证结果（真实命令与结果）", "相关测试/vet 通过":
		return BriefItemValidation
	case "分析结论（证据定位到文件/命令结果）", "直接答复":
		return BriefItemConclusion
	case "未完成与风险明示，不伪造改动/验证":
		return BriefItemDisclosure
	}
	return BriefItemCustom
}

// briefItemKind 取条目类别:显式 Kind 优先,缺省走旧数据推导。
func briefItemKind(it BriefItem) string {
	if k := strings.TrimSpace(it.Kind); k != "" {
		return k
	}
	return legacyBriefItemKind(it.Text)
}

// BriefCheck 是汇报里对契约一条的核对结果：Done 只在有可追溯证据时
// 为真（关联 plan 步的 evidence、真实工具记录），无证据明示未完成，
// 不靠模型自报。
type BriefCheck struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Done bool   `json:"done"`
	// State: done 已核对完成 / unfinished 未完成 / unverified 无可追溯
	// 证据未核对（不等于没做，但不冒充完成，也不触发一键继续）。
	State string `json:"state,omitempty"`
	// Acceptance 是验收口径:关联 plan 步写了步级 acceptance 时取
	// 它(多步拼接),没写则为契约条目本身——带 briefRefs 时步级
	// acceptance 可省略,呈现时与 Evidence 对照(验收/证据)。
	Acceptance string `json:"acceptance,omitempty"`
	Evidence   string `json:"evidence,omitempty"`
	// Amendment 是本轮修订明示(批 G):本条为本轮 brief_amend
	// 新增/取代旧条目时写清取代关系与原因;State=superseded
	// 的旧条目在此写明被谁取代。桌面与移动投影同源渲染。
	Amendment string `json:"amendment,omitempty"`
}

// briefKind 是接活分类：决定交付物/验收的默认口径。分类只看用户原话
// 的动词，不猜任务内容；分错时契约仍可在先回复里被用户纠正。
type briefKind int

const (
	briefAnswer briefKind = iota
	briefAnalysis
	briefChange
)

var (
	briefChangeWords   = []string{"修", "改", "实现", "新增", "添加", "删除", "重构", "优化", "写", "建", "做", "落地", "接入", "迁移", "升级", "打包", "构建", "提交", "推送", "发布", "开工", "批"}
	briefAnalysisWords = []string{"分析", "评审", "看看", "看一下", "为什么", "解释", "查", "排查", "定位", "评估", "对比", "盘点", "值得"}
	briefDecisionWords = []string{"选哪", "哪个方案", "拍板", "决定", "取舍", "要不要"}
	briefGoalCut       = regexp.MustCompile(`[。！？\n]`)
)

func classifyBrief(text string) briefKind {
	// 以分析/评审开头的任务即使提到优化/改动也是先分析,不承诺落盘。
	trimmed := strings.TrimSpace(text)
	for _, w := range []string{"分析", "评审", "盘点", "评估", "排查", "定位", "看看", "看一下"} {
		if strings.HasPrefix(trimmed, w) {
			return briefAnalysis
		}
	}
	for _, w := range briefChangeWords {
		if strings.Contains(text, w) {
			return briefChange
		}
	}
	for _, w := range briefAnalysisWords {
		if strings.Contains(text, w) {
			return briefAnalysis
		}
	}
	if strings.Contains(text, "？") || strings.Contains(text, "?") {
		return briefAnswer
	}
	// 无明确动词的短句按答复处理，长任务描述按改动处理：
	// 机器人模式的主场景是接活干活，契约宁可严一点。
	if len([]rune(strings.TrimSpace(text))) <= 24 {
		return briefAnswer
	}
	return briefChange
}

// briefGoal 从用户原话取目标句：首句、去客套前缀、限长。目标必须与
// 用户说的同一件事——先回复/plan/汇报同题一致靠它锚定，不另编目标。
func briefGoal(text string) string {
	goal := strings.TrimSpace(text)
	if loc := briefGoalCut.FindStringIndex(goal); loc != nil && loc[0] > 0 {
		goal = strings.TrimSpace(goal[:loc[0]])
	}
	for _, p := range []string{"请帮我", "帮我", "请", "麻烦"} {
		goal = strings.TrimSpace(strings.TrimPrefix(goal, p))
	}
	if goal == "" {
		goal = "处理本轮请求"
	}
	return Clip(goal, 100)
}

// newTaskBrief 接活时生成契约。交付物/验收按分类给可核对的默认口径，
// 用户原话里明说的验收/交付要求优先并入（见 explicitBriefItems）。
func newTaskBrief(text string) *TaskBrief {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	b := &TaskBrief{Goal: briefGoal(text)}
	switch classifyBrief(text) {
	case briefChange:
		b.Kind = "change"
	case briefAnalysis:
		b.Kind = "analysis"
	default:
		b.Kind = "answer"
	}
	switch classifyBrief(text) {
	case briefChange:
		b.Deliverables = []BriefItem{
			{ID: "D1", Text: "完成目标对应的改动并落盘", Kind: BriefItemChange},
			{ID: "D2", Text: "验证结果（真实命令与结果）", Kind: BriefItemValidation},
		}
		b.Acceptance = []BriefItem{
			{ID: "A1", Text: "改动覆盖目标且不越出边界", Kind: BriefItemCustom},
			{ID: "A2", Text: "相关测试/vet 通过", Kind: BriefItemValidation},
			{ID: "A3", Text: "未完成与风险明示，不伪造改动/验证", Kind: BriefItemDisclosure},
		}
		b.Boundaries = []string{"只做契约范围内的改动，契约外取舍先拍板"}
		if !strings.Contains(text, "推送") && !strings.Contains(text, "发布") {
			b.Boundaries = append(b.Boundaries, "不自行推送/发布，除非用户明说")
		}
	case briefAnalysis:
		b.Deliverables = []BriefItem{
			{ID: "D1", Text: "分析结论（证据定位到文件/命令结果）", Kind: BriefItemConclusion},
		}
		b.Acceptance = []BriefItem{
			{ID: "A1", Text: "结论有证据可追溯，不凭猜测", Kind: BriefItemCustom},
			{ID: "A2", Text: "未核实项与风险明示", Kind: BriefItemCustom},
		}
		b.Boundaries = []string{"只读分析，不改文件；要改先拍板"}
	default:
		b.Deliverables = []BriefItem{{ID: "D1", Text: "直接答复", Kind: BriefItemConclusion}}
		b.Acceptance = []BriefItem{{ID: "A1", Text: "答复覆盖问题要点", Kind: BriefItemCustom}}
		b.Boundaries = []string{"不改文件，除非用户要求"}
	}
	// 用户明说的交付/验收要求并入契约，排在默认条目之后、id 续号;
	// 与默认条目同文的不重复加。明说交付是 custom:只认关联 plan
	// 步证据核对,不因有改动/有结论自报达成。
	for _, it := range explicitBriefItems(text, "交付") {
		if briefHasItemText(b.Deliverables, it) {
			continue
		}
		b.Deliverables = append(b.Deliverables, BriefItem{
			ID: "D" + itoa(len(b.Deliverables)+1), Text: it, Kind: BriefItemCustom,
		})
	}
	for _, it := range explicitBriefItems(text, "验收") {
		if briefHasItemText(b.Acceptance, it) {
			continue
		}
		b.Acceptance = append(b.Acceptance, BriefItem{
			ID: "A" + itoa(len(b.Acceptance)+1), Text: it, Kind: BriefItemCustom,
		})
	}
	for _, w := range briefDecisionWords {
		if strings.Contains(text, w) {
			b.Decisions = append(b.Decisions, "方案取舍需用户拍板后执行，不自行猜测")
			break
		}
	}
	return b
}

// briefHasItemText 报告条目列表里是否已有同文条目(明说要求与
// 默认条目同文时不重复并入)。
func briefHasItemText(items []BriefItem, text string) bool {
	for _, it := range items {
		if it.Text == text {
			return true
		}
	}
	return false
}

// briefLabelVariants 是明说要求的标签写法:交付/交付物、
// 验收/验收标准/验收要求都认,长标签优先不重复匹配。
var briefLabelVariants = map[string][]string{
	"交付": {"交付物清单", "交付清单", "交付物", "交付"},
	"验收": {"验收标准", "验收要求", "验收清单", "验收"},
}

// briefBoundaryLabels 是分号后出现即断句的段名:「交付：X；
// 验收：Y」两条各归各;分号后是普通内容时分号是条目内部
// 标点,不截断(「交付：修登录；补测试」整条进契约)。
var briefBoundaryLabels = []string{
	"交付物", "交付", "验收标准", "验收要求", "验收",
	"边界", "目标", "需拍板", "拍板",
}

// explicitBriefItems 取原话里明说的交付/验收要求:「交付：…」
// 一句一条,标签后换行列表(交付：\n- 甲\n- 乙、编号列表、
// 「交付物如下：」)逐项一条,按出现顺序限长去重。引用里或
// 否定直接辖标签的(「不要写『交付：x』」「无需验收：y」)
// 不进契约;否定只辖本分句,「不要改接口，交付：修登录」
// 的明说交付照常进契约。
func explicitBriefItems(text, label string) []string {
	variants := briefLabelVariants[label]
	if len(variants) == 0 {
		variants = []string{label}
	}
	type hit struct {
		start, contentStart int
		listStart           bool // 标题式标签:内容直接是列表行
	}
	var hits []hit
	for i := 0; i < len(text); {
		matched := ""
		for _, v := range variants {
			for _, suffix := range []string{"如下", "包括", "为", ""} {
				for _, sep := range []string{"：", ":"} {
					cand := v + suffix + sep
					if strings.HasPrefix(text[i:], cand) &&
						len(cand) > len(matched) {
						matched = cand
					}
				}
			}
			// 标题式标签:行首「交付」后直接换行接列表。
			if strings.HasPrefix(text[i:], v+"\n") &&
				briefLabelAtLineStart(text, i) &&
				len(v)+1 > len(matched) {
				matched = v + "\n"
			}
		}
		if matched == "" {
			_, size := utf8.DecodeRuneInString(text[i:])
			i += size
			continue
		}
		hits = append(hits, hit{i, i + len(matched),
			strings.HasSuffix(matched, "\n")})
		i += len(matched)
	}
	var out []string
	seen := map[string]bool{}
	add := func(it string) bool {
		it = Clip(strings.TrimSpace(strings.Trim(it, "「」『』“”\"' ")), 80)
		it = strings.TrimSpace(strings.TrimSuffix(it, "。"))
		if it != "" && !seen[it] {
			seen[it] = true
			out = append(out, it)
		}
		return len(out) >= 4
	}
	for _, h := range hits {
		if briefLabelNegatedOrQuoted(text, h.start) {
			continue
		}
		rest := text[h.contentStart:]
		if h.listStart {
			items, isList := briefListItems(rest)
			if isList {
				for _, it := range items {
					if add(it) {
						return out
					}
				}
			}
			continue
		}
		// 标签后换行:列表逐项抽;无列表时紧跟的一行段落
		// 整句抽,不被换行截空。
		if trimmed := strings.TrimLeft(rest, " \t"); strings.HasPrefix(trimmed, "\n") {
			items, isList := briefListItems(trimmed[1:])
			if isList {
				for _, it := range items {
					if add(it) {
						return out
					}
				}
				continue
			}
			if len(items) > 0 && add(items[0]) {
				return out
			}
			continue
		}
		// 行内写法:断句于句末标点/换行,或分号后跟段名标签。
		cut := len(rest)
		for i := 0; i < len(rest); {
			r, size := utf8.DecodeRuneInString(rest[i:])
			if r == '。' || r == '！' || r == '？' || r == '\n' {
				cut = i
				break
			}
			if r == '；' || r == ';' {
				after := strings.TrimSpace(rest[i+size:])
				boundary := false
				for _, lb := range briefBoundaryLabels {
					if strings.HasPrefix(after, lb+"：") ||
						strings.HasPrefix(after, lb+":") {
						boundary = true
						break
					}
				}
				if boundary {
					cut = i
					break
				}
			}
			i += size
		}
		for _, it := range splitInlineBriefList(rest[:cut]) {
			if add(it) {
				return out
			}
		}
	}
	return out
}

// briefLabelAtLineStart 报告标签是否在行首(允许 markdown
// 标题/列表/加粗标记在前),标题式标签只认行首写法。
func briefLabelAtLineStart(text string, start int) bool {
	lineStart := strings.LastIndex(text[:start], "\n") + 1
	prefix := strings.TrimSpace(text[lineStart:start])
	prefix = strings.Trim(prefix, "#>*-•· \t")
	return prefix == ""
}

// briefListItems 取标签后换行的内容:连续列表行逐项返回
// (isList=true);不是列表时返回紧跟的一行段落(至多一条,
// 段名行/空行开头返回空)。列表前的空行允许,列表后的普通
// 段落与其它段名结束列表,不串段。
func briefListItems(rest string) (items []string, isList bool) {
	lines := strings.Split(rest, "\n")
	i := 0
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++ // 标签与列表之间的空行
	}
	if i >= len(lines) {
		return nil, false
	}
	if _, ok := stripBriefListMarker(lines[i]); !ok {
		// 纯段落:只认紧跟标签的一行(i==0),空行后的段落
		// 是正文不抽;段名行是下一段不抽。
		if i > 0 || briefLineIsBoundaryLabel(lines[i]) {
			return nil, false
		}
		return []string{briefCutAtBoundaryLabel(lines[i])}, false
	}
	for ; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" || briefLineIsBoundaryLabel(line) {
			break
		}
		item, ok := stripBriefListMarker(line)
		if !ok {
			break // 列表后普通段落不串进条目
		}
		items = append(items, briefCutAtBoundaryLabel(item))
	}
	return items, true
}

// briefLineIsBoundaryLabel 报告一行是不是段名标签行
// (交付/验收/边界…),列表到此结束。
func briefLineIsBoundaryLabel(line string) bool {
	trimmed := strings.TrimSpace(strings.TrimLeft(
		strings.TrimSpace(line), "#>*-•· \t"))
	for _, lb := range briefBoundaryLabels {
		if trimmed == lb || strings.HasPrefix(trimmed, lb+"：") ||
			strings.HasPrefix(trimmed, lb+":") ||
			strings.HasPrefix(trimmed, lb+"如下") {
			return true
		}
	}
	return false
}

// briefCutAtBoundaryLabel 截掉条目内分号后的段名部分
// (「修登录；验收：全绿」条目只留修登录)。
func briefCutAtBoundaryLabel(s string) string {
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == '；' || r == ';' {
			after := strings.TrimSpace(s[i+size:])
			for _, lb := range briefBoundaryLabels {
				if strings.HasPrefix(after, lb+"：") ||
					strings.HasPrefix(after, lb+":") {
					return strings.TrimSpace(s[:i])
				}
			}
		}
		if r == '。' {
			return strings.TrimSpace(s[:i])
		}
		i += size
	}
	return strings.TrimSpace(s)
}

// stripBriefListMarker 剥列表标记(- / * / • / 1. / 1、/
// (1) / 一、),返回条目正文;不是列表行返回 false。
// 小数与时刻不是编号:「3.5倍」「12:30」不剥。
func stripBriefListMarker(line string) (string, bool) {
	t := strings.TrimSpace(line)
	for _, bullet := range []string{"- ", "* ", "• ", "· ", "•", "·"} {
		if strings.HasPrefix(t, bullet) {
			return strings.TrimSpace(t[len(bullet):]), true
		}
	}
	// 中文数字编号:一、二、…十、
	if idx := strings.Index(t, "、"); idx > 0 && idx <= 9 {
		head := t[:idx]
		isNum := true
		for _, r := range head {
			if !strings.ContainsRune("一二三四五六七八九十", r) {
				isNum = false
				break
			}
		}
		if isNum {
			return strings.TrimSpace(t[idx+len("、"):]), true
		}
	}
	// 阿拉伯编号:(1) / 1. / 1、/ 1) / 1：
	s := t
	if strings.HasPrefix(s, "(") || strings.HasPrefix(s, "（") {
		close := strings.IndexAny(s, ")）")
		if close > 1 && isAllDigits(s[1:close]) {
			_, size := utf8.DecodeRuneInString(s[close:])
			return strings.TrimSpace(s[close+size:]), true
		}
		return "", false
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i > 3 || i >= len(s) {
		return "", false
	}
	sep, size := utf8.DecodeRuneInString(s[i:])
	if !strings.ContainsRune(".、)）:：", sep) {
		return "", false
	}
	rest := strings.TrimSpace(s[i+size:])
	// 点/冒号后紧跟数字是小数/时刻(3.5、12:30),不是编号。
	if (sep == '.' || sep == ':' || sep == '：') && rest != "" &&
		rest[0] >= '0' && rest[0] <= '9' &&
		!strings.ContainsRune(" \t", rune(s[i+size])) {
		return "", false
	}
	if rest == "" {
		return "", false
	}
	return rest, true
}

// splitInlineBriefList 拆行内列表写法:「1. 甲 2. 乙」
// 「- 甲；- 乙」逐项;普通一句原样一条(剥首个列表标记)。
func splitInlineBriefList(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	// 分号分隔的项目符号列表。
	if strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "* ") {
		var out []string
		for _, part := range strings.FieldsFunc(s, func(r rune) bool {
			return r == '；' || r == ';'
		}) {
			if item, ok := stripBriefListMarker(part); ok {
				out = append(out, item)
			} else if strings.TrimSpace(part) != "" {
				out = append(out, strings.TrimSpace(part))
			}
		}
		return out
	}
	// 编号列表:首项编号为 1 且后续编号递增出现才拆,
	// 避免把正文里的数字误拆。
	if _, ok := stripBriefListMarker(s); ok {
		var out []string
		rest := s
		for n := 1; ; n++ {
			item, ok := stripBriefListMarker(rest)
			if !ok {
				break
			}
			// 找下一个编号标记的位置(空格/分号后)。
			nextAt := -1
			for _, sep := range []string{" ", "；", ";", "、"} {
				marker := sep + itoa(n+1)
				for _, tail := range []string{".", "、", ")", "）"} {
					if idx := strings.Index(item, marker+tail); idx >= 0 &&
						(nextAt < 0 || idx < nextAt) {
						nextAt = idx
					}
				}
			}
			if nextAt < 0 {
				out = append(out, item)
				rest = ""
				break
			}
			out = append(out, strings.TrimSpace(item[:nextAt]))
			rest = strings.TrimSpace(item[nextAt+1:])
			// rest 以分号开头时剥掉再认编号。
			rest = strings.TrimSpace(strings.TrimLeft(rest, "；;"))
		}
		if len(out) > 1 {
			return out
		}
		if len(out) == 1 {
			return out
		}
	}
	return []string{s}
}

// briefLabelNegatedOrQuoted 报告标签出现处是不是在引用或
// 否定辖域里。引用按全文未闭合引号判定,句界不重置
// (「旧事。交付：x」仍在引用内);否定只辖本分句(逗号/
// 顿号/句界之后重新起算,「不要改接口，交付：修登录」
// 不误杀),转折「而是」之后也不再辖。
func briefLabelNegatedOrQuoted(text string, start int) bool {
	before := text[:start]
	for _, pair := range [][2]string{
		{"「", "」"}, {"『", "』"}, {"“", "”"}, {"《", "》"},
	} {
		if strings.Count(before, pair[0]) > strings.Count(before, pair[1]) {
			return true
		}
	}
	if strings.Count(before, "\"")%2 == 1 {
		return true
	}
	clause := before
	if i := strings.LastIndexAny(clause, "。！？\n；;，,、"); i >= 0 {
		_, size := utf8.DecodeRuneInString(clause[i:])
		clause = clause[i+size:]
	}
	if i := strings.LastIndex(clause, "而是"); i >= 0 {
		clause = clause[i+len("而是"):]
	}
	for _, neg := range []string{
		"不要", "不用", "无需", "无须", "不需", "不必", "不要求",
		"不是", "并非", "别写", "别加", "勿", "禁止", "没有",
		"不算", "不要写",
	} {
		if strings.Contains(clause, neg) {
			return true
		}
	}
	trimmed := strings.TrimSpace(clause)
	return strings.HasSuffix(trimmed, "「") || strings.HasSuffix(trimmed, "『") ||
		strings.HasSuffix(trimmed, "“") || strings.HasSuffix(trimmed, "\"")
}

// items 返回全部可核对条目（交付物在前、验收在后），汇报逐项核对用。
func (b *TaskBrief) items() []BriefItem {
	if b == nil {
		return nil
	}
	out := make([]BriefItem, 0, len(b.Deliverables)+len(b.Acceptance))
	out = append(out, b.Deliverables...)
	out = append(out, b.Acceptance...)
	return out
}

// briefAck 是基于契约的先回复兜底：确认目标/交付物/验收，不承诺
// 时长、不写模板打算。AI 首段文本到达后仍被替换（captureRobotAck），
// 但 preamble 要求 AI 的先回复同样按契约确认。
func briefAck(b *TaskBrief) string {
	if b == nil {
		return "收到，这个我来办。后台推进，做完向你汇报。"
	}
	var d, a []string
	for _, it := range b.Deliverables {
		if it.SupersededBy == "" {
			d = append(d, it.Text)
		}
	}
	for _, it := range b.Acceptance {
		if it.SupersededBy == "" {
			a = append(a, it.Text)
		}
	}
	ack := "收到。目标：" + Clip(b.Goal, 60) + "；交付：" + Clip(strings.Join(d, "、"), 80)
	if len(a) > 0 {
		ack += "；验收：" + Clip(strings.Join(a, "、"), 80)
	}
	return ack + "。后台推进，做完逐项汇报。"
}

// briefPreamble 把契约拼进模型上下文：先回复/plan/子任务/汇报全按
// 同一份契约走，条目 id 是贯通的锚。st 是三插件装载核对结果,
// preamble 工具面段按它投影(见 robotPreambleFor)。
func briefPreamble(b *TaskBrief, st RobotPolicyStatus) string {
	if b == nil {
		return robotPreambleFor(st)
	}
	var sb strings.Builder
	sb.WriteString(robotPreambleFor(st))
	sb.WriteString("\n【任务契约】目标：" + b.Goal + "\n")
	for _, it := range b.Deliverables {
		sb.WriteString("- 交付 " + it.ID + "：" + it.Text + briefSupersededNote(it) + "\n")
	}
	for _, it := range b.Acceptance {
		sb.WriteString("- 验收 " + it.ID + "：" + it.Text + briefSupersededNote(it) + "\n")
	}
	for _, s := range b.Boundaries {
		sb.WriteString("- 边界：" + s + "\n")
	}
	for _, s := range b.Decisions {
		sb.WriteString("- 需拍板：" + s + "\n")
	}
	sb.WriteString("先回复按契约确认目标/交付物/验收（用自己的话，不要模板承诺时长）；" +
		"plan_set 每步用 briefRefs 关联契约条目 id（如 [\"A1\",\"D1\"]）——带 briefRefs 时 acceptance 可省略（验收以契约条目为准），" +
		"只有比契约更细的步级标准才写 acceptance；步 id 可省略（宿主补稳定 id），完成时 plan_update 按 id 或序号带 evidence（真实命令+结果/改动文件）；" +
		"派 subagent 时带 briefRefs 与 expectedOutput（预期产出），派编排任务 bot_task_assign 也可带 briefRefs，prompt/brief 里写清契约相关条目与边界；" +
		"汇报逐项核对契约条目（完成/未完成），改动列文件与 diff、验证贴真实命令结果、产物给路径或链接，" +
		"没有改动就不要编改动段，结论必须能追溯到文件/diff/验证证据。" +
		"契约条目执行中确需调整时用 brief_amend 修订：只能新增条目、或以新条目 supersede 旧条目（带 reason 说明为什么），" +
		"不能删改已有验收——被取代的旧条目保留留痕、汇报明示，核对口径以新条目为准；不要用修订降低验收门槛自证完成。")
	return sb.String()
}

// inheritBrief 在「继续未完成」轮次复用上一轮契约：同题续跑条目 id
// 不变，汇报核对的是同一份契约。返回深拷贝（批 G）：续跑轮次的
// brief_amend 修订只改本轮契约，不能串改上一轮消息上已落盘的
// 契约与汇报核对口径。找不到上一轮契约时返回 nil。
func inheritBrief(s *Session, text string) *TaskBrief {
	if s == nil || !strings.HasPrefix(strings.TrimSpace(text), "继续上一轮未完成") {
		return nil
	}
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if m := s.Messages[i]; m != nil && m.Brief != nil {
			return cloneBrief(m.Brief)
		}
	}
	return nil
}

// briefSupersededNote 给被取代条目拼标注（preamble/展示共用口径）。
func briefSupersededNote(it BriefItem) string {
	if it.SupersededBy == "" {
		return ""
	}
	return "（已被 " + it.SupersededBy + " 取代，核对以 " + it.SupersededBy + " 为准）"
}

// briefSectionItems 取某段条目切片指针；段名非法返回 nil。
func (b *TaskBrief) briefSectionItems(section string) *[]BriefItem {
	switch section {
	case BriefSectionDeliverable:
		return &b.Deliverables
	case BriefSectionAcceptance:
		return &b.Acceptance
	}
	return nil
}

// briefItemByID 按 id 查条目（含已被取代的）；找不到返回 nil。
func (b *TaskBrief) briefItemByID(id string) *BriefItem {
	if b == nil {
		return nil
	}
	for _, list := range [][]BriefItem{b.Deliverables, b.Acceptance} {
		for i := range list {
			if strings.EqualFold(list[i].ID, id) {
				// list 是切片头拷贝，元素仍指向原数组，可写回。
				return &list[i]
			}
		}
	}
	return nil
}

// nextBriefItemID 给某段分配新条目 id：前缀 D/A + 现有最大序号+1，
// 含已被取代条目，不复用任何旧 id（留痕可追溯）。
func nextBriefItemID(items []BriefItem, prefix string) string {
	maxN := 0
	for _, it := range items {
		if n, err := strconv.Atoi(strings.TrimPrefix(strings.ToUpper(it.ID), prefix)); err == nil && n > maxN {
			maxN = n
		}
	}
	return prefix + itoa(maxN+1)
}

// applyBriefAmendment 把一条修订应用到契约（批 G，append-only）：
// 只新增条目、或以新条目 supersede 同段现行条目；已有条目永不
// 删改。校验不过返回错误且契约不变（调用方把被拒尝试留痕）。
// 新条目 id 由宿主分配；新条目一律 custom——supersede 不继承
// 旧条目 Kind:新文案是模型自拟的,继承 disclosure/conclusion
// 会让任意文案靠汇报段落自证完成,继承 validation/change 也
// 能把任意文案挂到无关验证/改动上。降 custom 后只认关联 plan
// 步证据(且证据须有工具记录佐证,见 checkBrief),不自报达成;
// 旧条目原文与取代关系留痕明示,降门槛修订一眼可见。
func applyBriefAmendment(b *TaskBrief, req BriefAmendment) (BriefAmendment, error) {
	if b == nil {
		return req, fmt.Errorf("本轮没有任务契约，不能修订（AGENT 模式不强制契约）")
	}
	req.Section = strings.ToLower(strings.TrimSpace(req.Section))
	req.Text = strings.TrimSpace(req.Text)
	req.Reason = strings.TrimSpace(req.Reason)
	req.Supersedes = strings.ToUpper(strings.TrimSpace(req.Supersedes))
	if canon, ok := canonicalBriefRef(req.Supersedes); ok {
		req.Supersedes = canon // A01→A1,与 briefRefs 同口径(批5)
	}
	items := b.briefSectionItems(req.Section)
	if items == nil {
		return req, fmt.Errorf("brief_amend 的 section 必须是 deliverable 或 acceptance，收到 %q", req.Section)
	}
	if req.Text == "" {
		return req, fmt.Errorf("brief_amend 的 text 不能为空：修订只能新增条目，不能删改已有验收")
	}
	if len([]rune(req.Text)) > briefAmendTextMaxRunes {
		return req, fmt.Errorf("brief_amend 的 text 不能超过 %d 字（不静默截断验收口径）", briefAmendTextMaxRunes)
	}
	if req.Reason == "" {
		return req, fmt.Errorf("brief_amend 必须带 reason 说明为什么修订，汇报要明示")
	}
	if len([]rune(req.Reason)) > briefAmendTextMaxRunes {
		return req, fmt.Errorf("brief_amend 的 reason 不能超过 %d 字", briefAmendTextMaxRunes)
	}
	if len(*items) >= briefSectionItemsMax {
		return req, fmt.Errorf("契约%s条目已达上限 %d 条，不能再修订新增；先按现行契约汇报，未完成明示", req.Section, briefSectionItemsMax)
	}
	kind := BriefItemCustom
	var old *BriefItem
	if req.Supersedes != "" {
		old = b.briefItemByID(req.Supersedes)
		if old == nil {
			return req, fmt.Errorf("brief_amend 的 supersedes %q 不在契约里，不能取代不存在的条目", req.Supersedes)
		}
		// 跨段取代会让交付/验收口径串段：旧条目必须在本段内。
		inSection := false
		for i := range *items {
			if strings.EqualFold((*items)[i].ID, req.Supersedes) {
				old = &(*items)[i]
				inSection = true
				break
			}
		}
		if !inSection {
			return req, fmt.Errorf("brief_amend 不能跨段取代：%s 不在 %s 段", req.Supersedes, req.Section)
		}
		if old.SupersededBy != "" {
			return req, fmt.Errorf("契约条目 %s 已被 %s 取代，不能重复取代；要改口径请 supersede 现行条目 %s", old.ID, old.SupersededBy, old.SupersededBy)
		}
		if old.Text == req.Text {
			return req, fmt.Errorf("brief_amend 的新条目与 %s 原文相同，无需修订", old.ID)
		}
		// kind 保持 custom:不继承旧类别(见函数注释)。
	}
	for _, it := range *items {
		if it.SupersededBy == "" && it.Text == req.Text {
			return req, fmt.Errorf("契约现行条目 %s 已是同一文案，不能重复新增", it.ID)
		}
	}
	prefix := "D"
	if req.Section == BriefSectionAcceptance {
		prefix = "A"
	}
	req.ID = nextBriefItemID(*items, prefix)
	req.Rejected = ""
	*items = append(*items, BriefItem{ID: req.ID, Text: req.Text, Kind: kind})
	if old != nil {
		// append 可能搬移数组，old 指针可能指向旧数组：按 id 重新定位再标。
		for i := range *items {
			if strings.EqualFold((*items)[i].ID, req.Supersedes) {
				(*items)[i].SupersededBy = req.ID
				break
			}
		}
	}
	b.Amendments = append(b.Amendments, req)
	return req, nil
}

// recordBriefAmendment 把一条已定版的修订记录折进契约（run 日志
// 重放/对账用）：记录已带宿主分配的 id 与被拒原因，按记录原样
// 追加条目与取代标注；同一条记录重复折入（重放+实时双路）按
// id+RunID+Rejected 去重，不重复追加。契约为空时不折（无契约
// 轮次的修订尝试只在 agent 侧报错，不进宿主真相）。
func recordBriefAmendment(b *TaskBrief, rec BriefAmendment) {
	if b == nil {
		return
	}
	for _, a := range b.Amendments {
		if a.ID == rec.ID && a.RunID == rec.RunID && a.Rejected == rec.Rejected &&
			a.Text == rec.Text && a.Supersedes == rec.Supersedes {
			healBriefSuperseded(b)
			return
		}
	}
	if rec.Rejected == "" && rec.ID != "" {
		if items := b.briefSectionItems(rec.Section); items != nil &&
			b.briefItemByID(rec.ID) == nil {
			// 重放与实时同口径:新条目恒 custom,不继承被取代
			// 条目的 Kind,防日志重放把自证类别复活。
			*items = append(*items, BriefItem{ID: rec.ID, Text: rec.Text, Kind: BriefItemCustom})
		}
		// 取代标注独立于新条目是否已存在:旧落盘契约已有新条目
		// 与修订留痕、却缺 SupersededBy 时也要补上(批5 自愈),
		// 否则被取代条目仍按现行口径核对。
		if rec.Supersedes != "" && b.briefItemByID(rec.ID) != nil {
			if old := b.briefItemByID(rec.Supersedes); old != nil &&
				old.SupersededBy == "" {
				old.SupersededBy = rec.ID
			}
		}
	}
	b.Amendments = append(b.Amendments, rec)
}

// healBriefSuperseded 按修订留痕补齐缺失的 SupersededBy:
// 旧落盘/部分写入的契约可能有 amendment 与新条目、旧条目却
// 没标取代,核对会把新旧两条都当现行。只补空缺,不改已有标注,
// 新条目不存在的留痕不伪造标注。
func healBriefSuperseded(b *TaskBrief) {
	if b == nil {
		return
	}
	for _, a := range b.Amendments {
		if a.Rejected != "" || a.ID == "" || a.Supersedes == "" {
			continue
		}
		if b.briefItemByID(a.ID) == nil {
			continue
		}
		if old := b.briefItemByID(a.Supersedes); old != nil &&
			old.SupersededBy == "" {
			old.SupersededBy = a.ID
		}
	}
}

// briefAmendmentNote 拼本轮修订明示：新增/取代关系+原因，汇报
// 核对行与风险行共用。非本轮（RunID 不符）返回空，续跑不重复
// 冒充新修订；被取代旧条目的口径明示不走这里（恒明示）。
func briefAmendmentNote(b *TaskBrief, itemID string, runID int) string {
	if b == nil {
		return ""
	}
	for _, a := range b.Amendments {
		if a.Rejected != "" || !strings.EqualFold(a.ID, itemID) || a.RunID != runID {
			continue
		}
		if a.Supersedes != "" {
			return "本轮修订：取代 " + a.Supersedes + "（原因：" + Clip(a.Reason, 80) + "），核对以本条为准"
		}
		return "本轮修订新增（原因：" + Clip(a.Reason, 80) + "）"
	}
	return ""
}

// BotBriefAmend 把 agent 侧 brief_amend 事件落到本轮契约（批 G）：
// 宿主是契约真相，修订在此复核——只能新增或 supersede 现行
// 条目，删改已有验收的尝试被拒且留痕进汇报风险，不拒绝工具、
// 不停轮。agent 侧已分配并回报模型的新条目 id 必须与宿主复核
// 分配一致（评审中 8）：不一致说明投影/事件折算已分歧，宁可
// 拒绝并留痕明示，也不静默改号让模型拿假 id 关联 plan。
// agent 侧校验被拒的留痕事件（Rejected 预置）原样落契约
// Amendments 进汇报风险，兑现被拒留痕承诺。成功与被拒都落
// run 日志 brief/amended 事件并 persist，崩溃后对账按日志
// 恢复修订口径。无契约轮次（AGENT/旧轮）不伪造契约，直接
// 忽略（agent 侧无契约时工具已报错）。
func (a *App) BotBriefAmend(botID, turn int, req BriefAmendment) {
	a.apply(func() {
		m, s := a.botTurn(botID, turn)
		if s == nil || m == nil || m.Brief == nil {
			return
		}
		req.RunID = m.ID
		var rec BriefAmendment
		if strings.TrimSpace(req.Rejected) != "" {
			// agent 侧被拒留痕：不应用、不再复核，原文落痕。
			rec = req
			rec.ID = ""
			m.Brief.Amendments = append(m.Brief.Amendments, rec)
		} else {
			// 先在克隆上复核：id 不一致/校验失败时契约不变。
			clone := cloneBrief(m.Brief)
			applied, err := applyBriefAmendment(clone, req)
			switch {
			case err != nil:
				rec = req
				rec.ID = ""
				rec.Rejected = err.Error()
				m.Brief.Amendments = append(m.Brief.Amendments, rec)
			case req.ID != "" && !strings.EqualFold(applied.ID, req.ID):
				rec = req
				rec.ID = ""
				rec.Rejected = fmt.Sprintf(
					"agent 侧分配的条目 id %s 与宿主契约复核分配的 %s 不一致（投影或事件折算分歧），修订未应用；请按汇报现行契约条目重新修订",
					req.ID, applied.ID)
				m.Brief.Amendments = append(m.Brief.Amendments, rec)
			default:
				m.Brief = clone
				rec = applied
			}
		}
		a.appendRunEvent(RunEvent{
			Type: RunEventBriefAmended, SessionID: s.ID, BotID: s.BotID,
			RunID: m.ID, Amendment: &rec,
			Label: Clip("契约修订 "+rec.ID+" "+rec.Text, 160),
		})
		// 修订后工作台 plan 快照同步新口径（被取代条目标注）。
		a.syncWorkbenchPlan(s, m.Brief)
		a.persist()
	})
}
