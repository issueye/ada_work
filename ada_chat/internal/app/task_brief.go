package app

import (
	"regexp"
	"strings"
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
}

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
	briefItemCut       = regexp.MustCompile(`[。！？；;\n]`)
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

// explicitBriefItems 取原话里「交付：…」「验收：…」这类明说要求，一句一条、限长去重。
func explicitBriefItems(text, label string) []string {
	var out []string
	seen := map[string]bool{}
	for _, sep := range []string{label + "：", label + ":"} {
		idx := 0
		for {
			i := strings.Index(text[idx:], sep)
			if i < 0 {
				break
			}
			rest := text[idx+i+len(sep):]
			// 分号也断句:「交付：X；验收：Y」两条各归各,不互相污染。
			if loc := briefItemCut.FindStringIndex(rest); loc != nil {
				rest = rest[:loc[0]]
			}
			it := Clip(strings.TrimSpace(rest), 80)
			if it != "" && !seen[it] {
				seen[it] = true
				out = append(out, it)
			}
			idx += i + len(sep)
			if len(out) >= 4 {
				return out
			}
		}
	}
	return out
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
		d = append(d, it.Text)
	}
	for _, it := range b.Acceptance {
		a = append(a, it.Text)
	}
	ack := "收到。目标：" + Clip(b.Goal, 60) + "；交付：" + Clip(strings.Join(d, "、"), 80)
	if len(a) > 0 {
		ack += "；验收：" + Clip(strings.Join(a, "、"), 80)
	}
	return ack + "。后台推进，做完逐项汇报。"
}

// briefPreamble 把契约拼进模型上下文：先回复/plan/子任务/汇报全按
// 同一份契约走，条目 id 是贯通的锚。
func briefPreamble(b *TaskBrief) string {
	if b == nil {
		return robotPreamble
	}
	var sb strings.Builder
	sb.WriteString(robotPreamble)
	sb.WriteString("\n【任务契约】目标：" + b.Goal + "\n")
	for _, it := range b.Deliverables {
		sb.WriteString("- 交付 " + it.ID + "：" + it.Text + "\n")
	}
	for _, it := range b.Acceptance {
		sb.WriteString("- 验收 " + it.ID + "：" + it.Text + "\n")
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
		"没有改动就不要编改动段，结论必须能追溯到文件/diff/验证证据。")
	return sb.String()
}

// inheritBrief 在「继续未完成」轮次复用上一轮契约：同题续跑条目 id
// 不变，汇报核对的是同一份契约。找不到上一轮契约时返回 nil。
func inheritBrief(s *Session, text string) *TaskBrief {
	if s == nil || !strings.HasPrefix(strings.TrimSpace(text), "继续上一轮未完成") {
		return nil
	}
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if m := s.Messages[i]; m != nil && m.Brief != nil {
			return m.Brief
		}
	}
	return nil
}
