package app

// 生成侧门禁（记忆批 C）：回顾/机器人自动生成的记忆与技能落盘前校验。
//
// 背景：回顾是盲判定——看不到已有技能清单、同主题换个 id 就生成
// 第二个；同一事实可同时落 user/project/task 块与统一记忆 Store
// 三处不查重；技能无结构校验、无密钥/PII 扫描；重要度 5 钉死
// 淘汰、回顾提示词还鼓励 4-5，块很快被钉满。
//
// 门禁口径（落盘前校验，不停轮、不拒绝工具本身）：
// - 密钥/PII 命中 → 拒绝写入，错误只报类别不回显命中值；
// - 近重复（与已有块条目/Store 记录/已有技能同主题）→ 拒绝并
// 点名已有出处，生成方据此跳过或改写，不静默落第二份；
// - 重要度 5 有上限：块内钉死条目达到上限后新写入降为 4
// （不拒绝、不淘汰已钉死的），结果明示降级。
//
// 只管生成侧（source=回顾/机器人、origin=retrospect）：用户手写、
// 界面编辑、宿主 current-task 快照不受门禁——用户自己的内容
// 用户说了算，宿主快照是状态不是生成物。

import (
	"fmt"
	"regexp"
	"strings"

	"ada_chat/internal/memory"
)

// secretPatterns 是密钥/PII 扫描表：命中即拒绝。只报类别，
// 绝不把命中值写进错误/日志（那等于把密钥抄进第二处）。
var secretPatterns = []struct {
	kind string
	re   *regexp.Regexp
}{
	{"私钥块", regexp.MustCompile(`-----BEGIN [A-Z]*PRIVATE KEY-----`)},
	{"API 密钥", regexp.MustCompile(`\b(sk|pk|rk)-[A-Za-z0-9_-]{16,}\b`)},
	{"API 密钥", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{"访问令牌", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}\b`)},
	{"访问令牌", regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`)},
	{"JWT", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{5,}\b`)},
	{"Bearer 令牌", regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._-]{16,}`)},
	{"密码赋值", regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|api[_-]?key|access[_-]?token|auth[_-]?token|token)\s*[:=]\s*\S{6,}`)},
	{"身份证号", regexp.MustCompile(`\b[1-9]\d{5}(19|20)\d{2}(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])\d{3}[\dXx]\b`)},
	{"银行卡号", regexp.MustCompile(`\b[1-9]\d{15,18}\b`)},
	{"手机号", regexp.MustCompile(`\b1[3-9]\d{9}\b`)},
}

// scanSecrets 扫描文本是否含密钥/PII，命中返回类别。
func scanSecrets(text string) (string, bool) {
	for _, p := range secretPatterns {
		if p.re.MatchString(text) {
			return p.kind, true
		}
	}
	return "", false
}

// nearDupThreshold 是近重复判定线：词集 Jaccard 达到它视为同一
// 事实/同主题。记忆一句话事实用 0.6（换个说法仍大半重合）；
// 技能正文长，用名称+描述+正文词集 0.5（同主题步骤大半重合）。
const (
	memoryNearDupThreshold = 0.6
	skillNearDupThreshold  = 0.5
)

// tokenSet 用统一记忆的检索分词（ASCII 整词、CJK 二元组）建词集，
// 与 Store 检索同口径，不另发明一套分词。
func tokenSet(text string) map[string]bool {
	out := map[string]bool{}
	for _, tok := range memory.Tokens(text) {
		out[tok] = true
	}
	return out
}

// jaccard 算两词集的 Jaccard 相似度；任一为空返回 0（短文本不靠
// 相似度判重，精确相等由各写入路径自己的去重管）。
func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for tok := range a {
		if b[tok] {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// normalizeFact 是精确去重的归一口径：去空白与标点后比较，
// 「用户偏好简体中文。」与「用户偏好简体中文」视为同一条。
func normalizeFact(text string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(text) {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' ||
			strings.ContainsRune("，。；：、.!?;:,·-—_()（）[]\"'“”‘’", r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// CheckGeneratedMemory 是生成侧记忆的落盘前门禁：密钥/PII 拒绝；
// 与已有块条目（user/project/task 跨块）或统一记忆 Store 可见
// 记录近重复拒绝并点名出处。块写入与 Store 写入共用这一份，
// 同一事实落三处的口子在这里收口。targetBlock 是本次要写的块
// （空=写 Store）：与目标处已有条目精确相同放行，交给该处自己
// 的去重（更新审计/重要度），门禁只拦跨处与近重复。
func (a *App) CheckGeneratedMemory(botID int, text string, targetBlock MemoryBlockKind) error {
	if kind, hit := scanSecrets(text); hit {
		return fmt.Errorf("记忆含疑似%s，已拒绝写入（密钥与隐私不进长期记忆）", kind)
	}
	bot := a.BotByID(botID)
	if bot == nil {
		return fmt.Errorf("机器人不存在")
	}
	norm := normalizeFact(text)
	toks := tokenSet(text)
	ws := a.EffectiveWorkspace(bot)
	for _, kind := range []MemoryBlockKind{BlockUser, BlockProject, BlockTask} {
		v, err := a.readBlock(botID, kind, ws)
		if err != nil {
			continue
		}
		for _, e := range v.Entries {
			if kind == targetBlock && normalizeFact(e.Text) == norm {
				continue
			}
			if normalizeFact(e.Text) == norm ||
				jaccard(toks, tokenSet(e.Text)) >= memoryNearDupThreshold {
				title, _ := blockTitle(kind)
				return fmt.Errorf("与已有记忆近重复（%s块：%s），未重复写入", title, clipRunes(e.Text, 60))
			}
		}
	}
	if store := a.Memory(); store != nil {
		scopes := a.ScopesForBot(botID)
		if recs, _, err := store.List("", 0, 0); err == nil {
			for _, rec := range recs {
				if !memory.Visible(rec.Scope, scopes) {
					continue
				}
				if targetBlock == "" && normalizeFact(rec.Text) == norm {
					continue
				}
				if normalizeFact(rec.Text) == norm ||
					jaccard(toks, tokenSet(rec.Text)) >= memoryNearDupThreshold {
					return fmt.Errorf("与统一记忆已有记录近重复（%s），未重复写入", clipRunes(rec.Text, 60))
				}
			}
		}
	}
	return nil
}

// maxPinnedEntries 是单块重要度 5（钉死不淘汰）的上限：按容量
// 约每 1000 字一条，user/task 2 条、project 3 条。超过后新写入
// 的 5 降为 4——钉死是稀缺资源，不能让回顾把整块钉满后
// 什么都淘汰不了、什么都写不进。
func maxPinnedEntries(cap int) int {
	n := cap / 1000
	if n < 1 {
		n = 1
	}
	return n
}

// checkGeneratedSkill 是回顾生成技能的落盘前门禁：结构校验
// （描述非空、正文有可执行步骤行）、密钥/PII 扫描、与已有技能
// 同主题近重复拒绝并点名已有 id。只对 origin=retrospect 生效，
// 用户手建技能不受此限。
func (a *App) checkGeneratedSkill(botID int, id, name, description, body string) error {
	if strings.TrimSpace(description) == "" {
		return fmt.Errorf("技能描述不能为空（要写清什么时候用）")
	}
	steps := 0
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		r := []rune(t)
		if strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") ||
			(len(r) > 2 && r[0] >= '0' && r[0] <= '9' && (r[1] == '.' || r[1] == '、')) {
			steps++
		}
	}
	if steps < 2 {
		return fmt.Errorf("技能正文缺少可执行步骤（至少 2 条列表/编号步骤），未写入")
	}
	for _, part := range []string{name, description, body} {
		if kind, hit := scanSecrets(part); hit {
			return fmt.Errorf("技能含疑似%s，已拒绝写入（密钥与隐私不进技能）", kind)
		}
	}
	bot := a.BotByID(botID)
	if bot == nil {
		return nil
	}
	toks := tokenSet(name + " " + description + " " + body)
	for _, sk := range a.SkillsForBot(bot) {
		if sk.ID == id {
			continue // 同 id 走 CreateSkill 的 existing 不覆盖口径
		}
		bodyText := ""
		if detail, err := a.SkillDetail(bot, sk.Scope, sk.ID); err == nil && detail != nil {
			bodyText = detail.Body
		}
		existing := tokenSet(sk.Name + " " + sk.Description + " " + bodyText)
		if normalizeFact(sk.Name) == normalizeFact(name) ||
			jaccard(toks, existing) >= skillNearDupThreshold {
			return fmt.Errorf("与已有技能同主题（%s：%s），未重复生成；需要补充请改已有技能", sk.ID, sk.Name)
		}
	}
	return nil
}
