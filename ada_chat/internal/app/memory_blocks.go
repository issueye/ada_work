package app

// 记忆分层（批 D）：每机器人四块常驻记忆 persona/user/project/task。
//
// 借鉴 Letta memory blocks 的「有界常驻块」与 OpenClaw 的 Markdown 记忆文件，
// 思路自研：块是有容量上限的 Markdown 文件，条目一行一条，来源/时间/重要度
// 以 HTML 注释附在行尾——人可直接改文件，宿主可解析审计，注入时只带正文。
// 与统一记忆 Store 的分工：Store 是可检索的长期事实库（条数不限、按相关度
// 召回）；块是每轮都该在场的少量稳定上下文（有界、整块注入）。临时过程
// （工具流水、一次性错误、当前进度细节）两者都不进，进任务工作台文件
// （见 task_workbench.go）。
//
// 四块的写者与时机（宿主强制，不靠模型自觉）：
//   - persona：人格/语气/价值观，正本就是家目录 SOUL.md（已有注入契约，
//     见 bot_soul.go），只许用户写（对话框灵魂页/记忆页/手改文件）；
//     机器人与回顾写 persona 一律拒绝——模型不许改写自己的人格。
//   - user：用户偏好/约束/身份/长期目标。回顾、机器人 memory_write(block)
//     与用户都可写。
//   - project：当前项目的稳定事实/决定/约定，按工作区路径分文件
//     （project-<hash>.md），换项目不串。写者同 user。
//   - task：当前长任务的跨会话摘要（目标/已完成证据指针/下一步/阻塞）。
//     宿主在机器人模式接活与轮次结束时以 key=current-task 替换写入；
//     回顾只许写未完成跟进事项，用户可改。
//
// 容量与淘汰：每块条目正文总字数有上限（见 blockCaps），单条 ≤300 字。
// 机器人/回顾追加超限时按「重要度低者先、旧者先」淘汰（重要度 5 不淘汰），
// 淘汰条目在返回值与文件头注释里明示计数，不静默丢；全是重要度 5 仍超限
// 则拒绝写入并报错。用户在界面编辑超限直接报错，由用户自己精简，宿主不
// 替用户删。块因此不无限膨胀。
//
// 注入：新会话首轮、宿主重启后首轮、块内容变化后的下一轮，宿主把
// user/project/task 三块拼进 preamble（persona 已在系统提示里，不重复）；
// 内容未变不重复注入，省 token。判定靠每会话已注入内容哈希（只在内存，
// 重启即失效——这正是重启后要重新注入的原因）。压缩（手动摘要/撤销、
// agent 侧自动 compaction）会把早期记忆块折叠掉：三条路径都清哈希，
// 下一轮整块重注入（见 clearMemoryInjection / NoteCompaction）。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// MemoryBlockKind 是记忆块种类。
type MemoryBlockKind string

const (
	BlockPersona MemoryBlockKind = "persona"
	BlockUser    MemoryBlockKind = "user"
	BlockProject MemoryBlockKind = "project"
	BlockTask    MemoryBlockKind = "task"
)

// blockCaps 是每块条目正文总字数上限。persona 与 SOUL 注入上限同源。
var blockCaps = map[MemoryBlockKind]int{
	BlockPersona: MaxSoulRunes,
	BlockUser:    2000,
	BlockProject: 3000,
	BlockTask:    2000,
}

// MaxBlockEntryRunes 是单条记忆正文上限：块里只放一句话事实，
// 长文进任务文件或技能，不进常驻块。
const MaxBlockEntryRunes = 300

// MemoryBlockEntry 是块里的一条记忆，带审计字段。
type MemoryBlockEntry struct {
	Text       string
	Source     string // 用户 / 机器人 / 回顾 / 宿主 / 手改
	At         time.Time
	Importance int // 1-5，0 按 3
	Key        string
}

// MemoryBlockView 是一块的完整视图，记忆页与注入共用同一份读取口径。
type MemoryBlockView struct {
	Kind    MemoryBlockKind
	Title   string
	Path    string
	Cap     int
	Used    int // 条目正文总字数（persona 为全文）
	Entries []MemoryBlockEntry
	// Text 仅 persona 用：SOUL.md 全文（条目模型不适用人格散文）。
	Text string
	// Updated 是文件修改时间（审计：最后何时被谁动过看条目来源）。
	Updated time.Time
	// Evicted 是历次自动淘汰的累计条数（文件头注释记账）。
	Evicted int
	// Workspace 仅 project 块：这块对应的工作区路径。
	Workspace string
}

// blockTitle 是块的中文名与写者规则一句话，界面与文件头共用。
func blockTitle(kind MemoryBlockKind) (title, rule string) {
	switch kind {
	case BlockPersona:
		return "人格 persona", "人格/语气/价值观（SOUL.md），只许用户写"
	case BlockUser:
		return "用户 user", "用户偏好/约束/长期目标，回顾与机器人可写"
	case BlockProject:
		return "项目 project", "当前项目的稳定事实与决定，换项目自动分块"
	case BlockTask:
		return "任务 task", "当前长任务摘要与未完成跟进，宿主自动更新"
	}
	return string(kind), ""
}

// ValidBlockKind 校验块种类字符串（memory.write 的 block 参数）。
func ValidBlockKind(raw string) (MemoryBlockKind, bool) {
	switch MemoryBlockKind(strings.TrimSpace(raw)) {
	case BlockPersona, BlockUser, BlockProject, BlockTask:
		return MemoryBlockKind(strings.TrimSpace(raw)), true
	}
	return "", false
}

// BotMemoryDir 返回机器人记忆块目录（data/ 下，模型经 fs 白名单可读，
// 但写入应走 memory_write(block) 让宿主 enforce 容量与审计）。
func (a *App) BotMemoryDir(botID int) string {
	return homePath(a.BotDataDir(botID), "memory")
}

// memoryBlockFile 返回某块的文件路径。project 按工作区哈希分文件，
// 文件头注释记工作区原文，哈希只做定位不做审计。
func (a *App) memoryBlockFile(botID int, kind MemoryBlockKind, workspace string) string {
	switch kind {
	case BlockPersona:
		return a.BotSoulFile(botID)
	case BlockUser:
		return homePath(a.BotMemoryDir(botID), "user.md")
	case BlockTask:
		return homePath(a.BotMemoryDir(botID), "task.md")
	case BlockProject:
		sum := sha256.Sum256([]byte(strings.TrimSpace(workspace)))
		return homePath(a.BotMemoryDir(botID), "project-"+hex.EncodeToString(sum[:4])+".md")
	}
	return ""
}

var blockMetaRe = regexp.MustCompile(`\s*<!--\s*mem\s+([^>]*?)-->\s*$`)

// parseBlockFile 解析块文件：`- 正文 <!-- mem src=.. at=.. imp=.. key=.. -->`
// 是条目；标题行与文件头注释是宿主生成的，跳过；其余非空行是手改内容，
// 按手改条目收（来源=手改），不丢弃。
func parseBlockFile(raw string) (entries []MemoryBlockEntry, evicted int) {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "# ") {
			continue
		}
		if strings.HasPrefix(trimmed, "<!--") {
			// 宿主生成的头注释（规则/记账）不是条目；手写注释同样跳过。
			if m := regexp.MustCompile(`evicted=(\d+)`).FindStringSubmatch(trimmed); m != nil {
				evicted, _ = strconv.Atoi(m[1])
			}
			continue
		}
		if !strings.HasPrefix(trimmed, "- ") && trimmed != "-" {
			entries = append(entries, MemoryBlockEntry{Text: trimmed, Source: "手改", Importance: 3})
			continue
		}
		body := strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))
		e := MemoryBlockEntry{Source: "手改", Importance: 3}
		if m := blockMetaRe.FindStringSubmatch(body); m != nil {
			body = strings.TrimSpace(blockMetaRe.ReplaceAllString(body, ""))
			for _, kv := range strings.Fields(m[1]) {
				k, v, ok := strings.Cut(kv, "=")
				if !ok {
					continue
				}
				switch k {
				case "src":
					e.Source = v
				case "at":
					e.At, _ = time.Parse(time.RFC3339, v)
				case "imp":
					e.Importance, _ = strconv.Atoi(v)
				case "key":
					e.Key = v
				}
			}
		}
		e.Text = body
		if e.Text != "" {
			entries = append(entries, e)
		}
	}
	return entries, evicted
}

// renderBlockFile 把条目渲染回 Markdown：标题+规则+记账头注释在前，
// 条目一行一条带审计注释。人手改后宿主重写不丢条目。
func renderBlockFile(kind MemoryBlockKind, workspace string, entries []MemoryBlockEntry, evicted int) string {
	title, rule := blockTitle(kind)
	var b strings.Builder
	b.WriteString("# 记忆块 · " + title + "\n")
	b.WriteString("<!-- block kind=" + string(kind) + " cap=" + itoa(blockCaps[kind]) +
		" evicted=" + itoa(evicted))
	if kind == BlockProject && workspace != "" {
		b.WriteString(" workspace=" + workspace)
	}
	b.WriteString(" -->\n")
	b.WriteString("<!-- " + rule + "；一行一条，行尾注释是来源/时间/重要度审计，不要删 -->\n\n")
	for _, e := range entries {
		b.WriteString("- " + e.Text + " <!-- mem src=" + e.Source)
		if !e.At.IsZero() {
			b.WriteString(" at=" + e.At.Format(time.RFC3339))
		}
		b.WriteString(" imp=" + itoa(normImportance(e.Importance)))
		if e.Key != "" {
			b.WriteString(" key=" + e.Key)
		}
		b.WriteString(" -->\n")
	}
	return b.String()
}

func normImportance(v int) int {
	if v <= 0 {
		return 3
	}
	if v > 5 {
		return 5
	}
	return v
}

func blockUsed(entries []MemoryBlockEntry) int {
	n := 0
	for _, e := range entries {
		n += len([]rune(e.Text))
	}
	return n
}

// readBlock 读一块（文件缺失 = 空块，不报错）。
func (a *App) readBlock(botID int, kind MemoryBlockKind, workspace string) (MemoryBlockView, error) {
	title, _ := blockTitle(kind)
	v := MemoryBlockView{Kind: kind, Title: title, Cap: blockCaps[kind],
		Path: a.memoryBlockFile(botID, kind, workspace), Workspace: workspace}
	if v.Path == "" {
		return v, fmt.Errorf("机器人没有家目录")
	}
	if kind == BlockPersona {
		text, _, err := a.ReadBotSoul(botID)
		if err != nil {
			return v, err
		}
		v.Text = text
		v.Used = len([]rune(text))
		if st, err := os.Stat(v.Path); err == nil {
			v.Updated = st.ModTime()
		}
		return v, nil
	}
	raw, err := os.ReadFile(v.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return v, nil
		}
		return v, fmt.Errorf("读取记忆块 %s 失败: %w", kind, err)
	}
	if st, err := os.Stat(v.Path); err == nil {
		v.Updated = st.ModTime()
	}
	v.Entries, v.Evicted = parseBlockFile(string(raw))
	v.Used = blockUsed(v.Entries)
	return v, nil
}

// MemoryBlocks 返回某机器人四块视图（project 按其当前工作区）。
func (a *App) MemoryBlocks(botID int) ([]MemoryBlockView, error) {
	bot := a.BotByID(botID)
	if bot == nil {
		return nil, fmt.Errorf("机器人不存在")
	}
	ws := a.EffectiveWorkspace(bot)
	out := make([]MemoryBlockView, 0, 4)
	for _, kind := range []MemoryBlockKind{BlockPersona, BlockUser, BlockProject, BlockTask} {
		v, err := a.readBlock(botID, kind, ws)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// writeBlockEntries 落盘一块条目（原子写）。
func (a *App) writeBlockEntries(botID int, kind MemoryBlockKind, workspace string, entries []MemoryBlockEntry, evicted int) error {
	path := a.memoryBlockFile(botID, kind, workspace)
	if path == "" {
		return fmt.Errorf("机器人没有家目录")
	}
	if len(entries) == 0 {
		// 空块删文件：没有记忆与空文件是同一件事，不留占位。
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return writeFileAtomic(path, []byte(renderBlockFile(kind, workspace, entries, evicted)))
}

// AppendBlockResult 是追加一条块记忆的结果，淘汰明示不静默。
type AppendBlockResult struct {
	Deduped bool
	Evicted []string
	Used    int
	Cap     int
	// ImportanceDowngraded 表示重要度 5 已达块内钉死上限，本条
	// 降为 4 写入（生成侧门禁，见 memory_gate.go）。
	ImportanceDowngraded bool
}

// AppendMemoryBlock 往块里追加/替换一条。source 是写者（用户/机器人/回顾/宿主），
// key 非空时替换同 key 旧条目（宿主的 current-task 摘要走这条）。
// persona 只许 source=用户，且走 SOUL 全文不走条目——这里直接拒绝，
// 界面编辑 persona 用 WriteBotSoul。
func (a *App) AppendMemoryBlock(botID int, kind MemoryBlockKind, text, source string, importance int, key string) (AppendBlockResult, error) {
	text = strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	if text == "" {
		return AppendBlockResult{}, fmt.Errorf("记忆正文不能为空")
	}
	if len([]rune(text)) > MaxBlockEntryRunes {
		return AppendBlockResult{}, fmt.Errorf("单条块记忆不能超过 %d 字（长文进任务文件），当前 %d 字",
			MaxBlockEntryRunes, len([]rune(text)))
	}
	if kind == BlockPersona {
		return AppendBlockResult{}, fmt.Errorf("persona 块（SOUL.md）只许用户在界面或文件里改，机器人与回顾不能写")
	}
	bot := a.BotByID(botID)
	if bot == nil {
		return AppendBlockResult{}, fmt.Errorf("机器人不存在")
	}
	// 生成侧门禁（批 C）：回顾/机器人写入先过密钥/PII 与跨块/
	// Store 近重复校验；用户与宿主快照（key 替换）不受限。
	generated := (source == "回顾" || source == "机器人") && key == ""
	if generated {
		if err := a.CheckGeneratedMemory(botID, text, kind); err != nil {
			return AppendBlockResult{}, err
		}
	}
	ws := a.EffectiveWorkspace(bot)
	v, err := a.readBlock(botID, kind, ws)
	if err != nil {
		return AppendBlockResult{}, err
	}
	entries := v.Entries
	res := AppendBlockResult{Cap: v.Cap}
	now := a.now()
	// 重要度 5 钉死上限（批 C）：生成侧写入时块内已钉满则降为 4，
	// 不拒绝也不淘汰已钉死的；同正文更新已有钉死条目不算新增。
	if generated && normImportance(importance) >= 5 {
		pinned := 0
		already := false
		for _, e := range entries {
			if normImportance(e.Importance) >= 5 {
				pinned++
				if e.Text == text {
					already = true
				}
			}
		}
		if !already && pinned >= maxPinnedEntries(v.Cap) {
			importance = 4
			res.ImportanceDowngraded = true
		}
	}
	// 同 key 替换 / 同正文去重：更新审计字段，不新增。
	replaced := false
	for i := range entries {
		if (key != "" && entries[i].Key == key) || entries[i].Text == text {
			entries[i].Text = text
			entries[i].Source = source
			entries[i].At = now
			entries[i].Importance = normImportance(importance)
			if key != "" {
				entries[i].Key = key
			}
			replaced = true
			res.Deduped = true
			break
		}
	}
	if !replaced {
		entries = append(entries, MemoryBlockEntry{
			Text: text, Source: source, At: now,
			Importance: normImportance(importance), Key: key,
		})
	}
	// 超限淘汰：重要度低者先、旧者先；重要度 5 与刚写入的这条不淘汰。
	evicted := v.Evicted
	for blockUsed(entries) > v.Cap {
		idx := -1
		for i, e := range entries {
			if normImportance(e.Importance) >= 5 || e.Text == text {
				continue
			}
			if idx < 0 || normImportance(e.Importance) < normImportance(entries[idx].Importance) ||
				(normImportance(e.Importance) == normImportance(entries[idx].Importance) &&
					e.At.Before(entries[idx].At)) {
				idx = i
			}
		}
		if idx < 0 {
			return AppendBlockResult{}, fmt.Errorf("记忆块 %s 已满（%d/%d 字）且剩余条目都是重要度 5，请先在记忆页精简再写",
				kind, blockUsed(entries), v.Cap)
		}
		res.Evicted = append(res.Evicted, entries[idx].Text)
		entries = append(entries[:idx], entries[idx+1:]...)
		evicted++
	}
	if err := a.writeBlockEntries(botID, kind, ws, entries, evicted); err != nil {
		return AppendBlockResult{}, err
	}
	res.Used = blockUsed(entries)
	return res, nil
}

// UpdateMemoryBlockEntry 用户在界面改一条（按下标）。超限报错不淘汰：
// 用户自己的编辑由用户精简，宿主不替删。persona 不走条目。
func (a *App) UpdateMemoryBlockEntry(botID int, kind MemoryBlockKind, idx int, text string) error {
	if kind == BlockPersona {
		return fmt.Errorf("persona 在灵魂页或记忆页整段编辑")
	}
	text = strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	if text == "" {
		return fmt.Errorf("记忆正文不能为空（删除请用删除按钮）")
	}
	if len([]rune(text)) > MaxBlockEntryRunes {
		return fmt.Errorf("单条块记忆不能超过 %d 字", MaxBlockEntryRunes)
	}
	bot := a.BotByID(botID)
	if bot == nil {
		return fmt.Errorf("机器人不存在")
	}
	ws := a.EffectiveWorkspace(bot)
	v, err := a.readBlock(botID, kind, ws)
	if err != nil {
		return err
	}
	if idx < 0 || idx >= len(v.Entries) {
		return fmt.Errorf("条目不存在（可能已被更新，请刷新）")
	}
	v.Entries[idx].Text = text
	v.Entries[idx].Source = "用户"
	v.Entries[idx].At = a.now()
	if used := blockUsed(v.Entries); used > v.Cap {
		return fmt.Errorf("记忆块 %s 超过容量（%d/%d 字），请精简后再保存", kind, used, v.Cap)
	}
	return a.writeBlockEntries(botID, kind, ws, v.Entries, v.Evicted)
}

// DeleteMemoryBlockEntry 删除一条；persona 删除 = 清空 SOUL.md。
func (a *App) DeleteMemoryBlockEntry(botID int, kind MemoryBlockKind, idx int) error {
	if kind == BlockPersona {
		return a.WriteBotSoul(botID, "")
	}
	bot := a.BotByID(botID)
	if bot == nil {
		return fmt.Errorf("机器人不存在")
	}
	ws := a.EffectiveWorkspace(bot)
	v, err := a.readBlock(botID, kind, ws)
	if err != nil {
		return err
	}
	if idx < 0 || idx >= len(v.Entries) {
		return fmt.Errorf("条目不存在（可能已被更新，请刷新）")
	}
	v.Entries = append(v.Entries[:idx], v.Entries[idx+1:]...)
	return a.writeBlockEntries(botID, kind, ws, v.Entries, v.Evicted)
}

// ClearMemoryBlock 清空整块（persona = 删 SOUL.md）。
func (a *App) ClearMemoryBlock(botID int, kind MemoryBlockKind) error {
	if kind == BlockPersona {
		return a.WriteBotSoul(botID, "")
	}
	bot := a.BotByID(botID)
	if bot == nil {
		return fmt.Errorf("机器人不存在")
	}
	return a.writeBlockEntries(botID, kind, a.EffectiveWorkspace(bot), nil, 0)
}

// memoryBlocksText 拼注入文本：user/project/task 三块条目正文（不带审计
// 注释），空块不占位；全空返回空串。persona 已在系统提示，不重复。
func (a *App) memoryBlocksText(botID int, workspace string) string {
	var sections []string
	for _, kind := range []MemoryBlockKind{BlockUser, BlockProject, BlockTask} {
		v, err := a.readBlock(botID, kind, workspace)
		if err != nil || len(v.Entries) == 0 {
			continue
		}
		title, _ := blockTitle(kind)
		var b strings.Builder
		b.WriteString("【记忆块 · " + title + "】\n")
		for _, e := range v.Entries {
			b.WriteString("- " + e.Text + "\n")
		}
		sections = append(sections, strings.TrimRight(b.String(), "\n"))
	}
	if len(sections) == 0 {
		return ""
	}
	return "【常驻记忆】以下是你的分层记忆块（persona 在系统提示的灵魂里），" +
		"与当前请求冲突时以用户最新说法为准；临时过程不要写进记忆块，写任务文件。\n" +
		strings.Join(sections, "\n")
}

// memoryRecoveryPreamble 决定本轮要不要注入记忆块+任务状态：新会话首轮、
// 宿主重启后（内存哈希为空）、块或任务摘要变化时注入；未变返回空串。
// 这是「新会话/重启后先恢复项目与任务状态」的宿主侧保证，不靠模型记得查。
func (a *App) memoryRecoveryPreamble(s *Session) string {
	if s == nil || s.BotID <= 0 {
		return ""
	}
	bot := a.BotByID(s.BotID)
	if bot == nil {
		return ""
	}
	ws := a.EffectiveWorkspace(bot)
	text := a.memoryBlocksText(s.BotID, ws)
	sum := sha256.Sum256([]byte(text))
	hash := hex.EncodeToString(sum[:8])
	a.memInjectMu.Lock()
	if a.memInjected == nil {
		a.memInjected = map[int]string{}
	}
	prev, injected := a.memInjected[s.ID]
	if injected && prev == hash {
		a.memInjectMu.Unlock()
		return ""
	}
	// 只暂存不落标记:preamble 拼好不等于已送达模型。发送成功
	// (confirmInjection)才写 memInjected;失败清暂存,下一轮重注入。
	if a.memStaged == nil {
		a.memStaged = map[int]string{}
	}
	a.memStaged[s.ID] = hash
	a.memInjectMu.Unlock()
	// 任务摘要只在每进程每会话首次注入时带（新会话/重启恢复）；之后
	// plan 变化不反复塞摘要，模型按工作台路径自己读四文件。
	if !injected {
		if task := a.latestTaskSummary(s.BotID); task != "" {
			if text != "" {
				text += "\n"
			}
			text += task
		}
	}
	return text
}

// clearMemoryInjection 清掉某会话的记忆注入哈希与暂存：压缩把早期
// 注入的记忆块折叠消失后，下一轮 preamble 必须整块重注入三块，
// 不能因为哈希未变就以为模型还看得见。手动摘要/撤销在宿主内直接
// 调用；agent 侧自动压缩经 NoteCompaction 上报后调用。
func (a *App) clearMemoryInjection(sessionID int) {
	a.memInjectMu.Lock()
	delete(a.memInjected, sessionID)
	delete(a.memStaged, sessionID)
	a.memInjectMu.Unlock()
}

// NoteCompaction 记录 agent 侧自动压缩已发生（control.Update
// kind=compaction/done，agent-loop 在 compact/summary 边界推进后
// 上报）：清该会话记忆注入哈希，下一轮重注入 user/project/task
// 三块。压缩发生在本轮中途，本轮剩余步数靠压缩摘要+工作台文件
// 续接（preamble 每轮带工作台路径），三块在下一轮补回——不在
// 本轮中途插入，避免打乱正在进行的工具序列。
func (a *App) NoteCompaction(botID, turn int) {
	a.apply(func() {
		_, s := a.botTurn(botID, turn)
		if s == nil {
			return
		}
		a.clearMemoryInjection(s.ID)
	})
}
