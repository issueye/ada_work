package ui

// 工作台 plan 页签结构化渲染:plan.md 是宿主维护的快照
// (契约+计划进度,见 app/task_workbench.go syncWorkbenchPlan),
// 原样 Markdown 渲染会把种子 HTML 注释、目标/交付/验收/边界
// 纯文本行、带长证据的步骤行整墙摊开。这里渲染前先剥 HTML
// 注释(四文件通用,原文视图仍看源码),plan.md 再解析成
// 契约分段行式+计划进度行式(状态点+步骤+状态),验收/证据
// 折叠页内展开,不弹窗。解析不出的行进 Extra 按 Markdown
// 渲染兜底,不丢内容;完全不像 plan 快照时整文件退回
// Markdown 渲染。

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// stripHTMLComments 剥掉 Markdown 里的 HTML 注释(单行/多行/
// 未闭合到文末),渲染视图不显示种子注释与宿主标记
// (如 deliverable 的 <!-- turn:N -->);围栏代码块与行内
// 代码段里的注释是字面内容,保留。只剩注释的行整行去掉,
// 不留空行墙。
func stripHTMLComments(src string) string {
	var out []string
	inFence, inComment := false, false
	fence := ""
	for _, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if !inComment && (strings.HasPrefix(trimmed, "```") ||
			strings.HasPrefix(trimmed, "~~~")) {
			marker := trimmed[:3]
			switch {
			case !inFence:
				inFence, fence = true, marker
			case marker == fence:
				inFence = false
			}
			out = append(out, line)
			continue
		}
		if inFence {
			out = append(out, line)
			continue
		}
		cleaned, had, still := stripCommentLine(line, inComment)
		inComment = still
		if had && strings.TrimSpace(cleaned) == "" {
			continue
		}
		if had {
			cleaned = strings.TrimRight(cleaned, " \t")
		}
		out = append(out, cleaned)
	}
	// 注释行去掉后相邻空行合并(围栏内不动),不留空行墙。
	var merged []string
	inFence, fence = false, ""
	for _, line := range out {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") ||
			strings.HasPrefix(trimmed, "~~~") {
			marker := trimmed[:3]
			switch {
			case !inFence:
				inFence, fence = true, marker
			case marker == fence:
				inFence = false
			}
		}
		if !inFence && trimmed == "" && len(merged) > 0 &&
			strings.TrimSpace(merged[len(merged)-1]) == "" {
			continue
		}
		merged = append(merged, line)
	}
	return strings.Join(merged, "\n")
}

// stripCommentLine 剥一行里的注释段:inComment 表示上一行
// 注释未闭合、本行先找 -->;返回清理后行、是否剥过、
// 行末是否仍在注释中。行内代码段(`...`)原样保留。
func stripCommentLine(line string, inComment bool) (string, bool, bool) {
	var b strings.Builder
	had := inComment
	i := 0
	for i < len(line) {
		if inComment {
			end := strings.Index(line[i:], "-->")
			if end < 0 {
				return b.String(), true, true
			}
			i += end + len("-->")
			inComment = false
			continue
		}
		if line[i] == '`' {
			// 行内代码段:同长反引号串闭合,段内不剥。
			n := 0
			for i+n < len(line) && line[i+n] == '`' {
				n++
			}
			ticks := line[i : i+n]
			if end := strings.Index(line[i+n:], ticks); end >= 0 {
				b.WriteString(line[i : i+n+end+n])
				i += n + end + n
				continue
			}
			b.WriteString(line[i:])
			break
		}
		if strings.HasPrefix(line[i:], "<!--") {
			had = true
			end := strings.Index(line[i+4:], "-->")
			if end < 0 {
				return b.String(), true, true
			}
			i += 4 + end + len("-->")
			continue
		}
		b.WriteByte(line[i])
		i++
	}
	return b.String(), had, inComment
}

// wbContractRow 是契约一条交付/验收:id+正文。
type wbContractRow struct {
	ID   string
	Text string
}

// wbPlanStepRow 是计划进度一步:状态点+id+步骤+状态,
// 契约引用/验收/证据进折叠展开。
type wbPlanStepRow struct {
	ID         string
	Content    string
	Status     string // pending|in_progress|blocked|completed
	Refs       string
	Acceptance string
	Evidence   string
}

func (st wbPlanStepRow) statusText() string {
	switch st.Status {
	case "completed":
		return "已完成"
	case "in_progress":
		return "进行中"
	case "blocked":
		return "阻塞"
	}
	return "待办"
}

func (st wbPlanStepRow) tone() int {
	switch st.Status {
	case "completed":
		return rowToneSuccess
	case "in_progress":
		return rowToneAmber
	case "blocked":
		return rowToneError
	}
	return rowToneGray
}

// wbPlanDoc 是 plan.md 快照的解析结果;Extra 是没认出的行
// (Markdown 兜底),Structured 为假时整文件不走行式。
type wbPlanDoc struct {
	Goal         string
	Deliverables []wbContractRow
	Acceptance   []wbContractRow
	Amendments   []string
	Boundaries   []string
	Progress     string // 如 2/3
	Steps        []wbPlanStepRow
	NoPlan       bool
	Extra        string
	Structured   bool
}

// parseWorkbenchPlan 解析宿主 plan.md 快照格式(目标行、
// - 交付/验收/修订/边界行、## 计划进度 与 - [x] 步骤行)。
// 输入应先剥注释;认不出的非空行收进 Extra 不丢。
func parseWorkbenchPlan(content string) wbPlanDoc {
	var doc wbPlanDoc
	var extra []string
	inProgress := false
	for _, line := range strings.Split(content, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "# ") {
			if t != "# 任务计划" {
				extra = append(extra, line)
			}
			continue
		}
		if strings.HasPrefix(t, "## ") {
			head := strings.TrimSpace(t[3:])
			if strings.HasPrefix(head, "计划进度") {
				doc.Progress = strings.TrimSpace(
					strings.TrimPrefix(head, "计划进度"))
				inProgress = true
			} else {
				inProgress = false
				extra = append(extra, line)
			}
			continue
		}
		if inProgress {
			if t == "（尚未 plan_set）" {
				doc.NoPlan = true
				continue
			}
			if step, ok := parseWBPlanStep(t); ok {
				doc.Steps = append(doc.Steps, step)
				continue
			}
			extra = append(extra, line)
			continue
		}
		if strings.HasPrefix(t, "目标：") ||
			strings.HasPrefix(t, "目标:") {
			doc.Goal = strings.TrimSpace(strings.TrimPrefix(
				strings.TrimPrefix(t, "目标："), "目标:"))
			continue
		}
		if strings.HasPrefix(t, "- ") {
			body := strings.TrimSpace(t[2:])
			switch {
			case strings.HasPrefix(body, "交付"):
				doc.Deliverables = append(doc.Deliverables,
					parseWBContractRow(body, "交付"))
				continue
			case strings.HasPrefix(body, "验收"):
				doc.Acceptance = append(doc.Acceptance,
					parseWBContractRow(body, "验收"))
				continue
			case strings.HasPrefix(body, "修订"):
				doc.Amendments = append(doc.Amendments, body)
				continue
			case strings.HasPrefix(body, "边界：") ||
				strings.HasPrefix(body, "边界:"):
				doc.Boundaries = append(doc.Boundaries,
					strings.TrimSpace(strings.TrimPrefix(
						strings.TrimPrefix(body, "边界："), "边界:")))
				continue
			}
		}
		extra = append(extra, line)
	}
	doc.Extra = strings.TrimSpace(strings.Join(extra, "\n"))
	doc.Structured = doc.Goal != "" || len(doc.Deliverables) > 0 ||
		len(doc.Acceptance) > 0 || len(doc.Boundaries) > 0 ||
		len(doc.Steps) > 0 || doc.Progress != ""
	return doc
}

// parseWBContractRow 解析「交付 D1：正文」/「验收：正文」:
// 标签与冒号之间无空格的短 token 作 id,其余全进正文。
func parseWBContractRow(body, label string) wbContractRow {
	rest := strings.TrimSpace(strings.TrimPrefix(body, label))
	colon, colonLen := -1, 0
	if i := strings.Index(rest, "："); i >= 0 {
		colon, colonLen = i, len("：")
	}
	if i := strings.Index(rest, ":"); i >= 0 &&
		(colon < 0 || i < colon) {
		colon, colonLen = i, 1
	}
	if colon < 0 {
		return wbContractRow{Text: rest}
	}
	head := strings.TrimSpace(rest[:colon])
	text := strings.TrimSpace(rest[colon+colonLen:])
	if head == "" || strings.ContainsAny(head, " \t") ||
		len([]rune(head)) > 16 {
		if head != "" {
			text = head + "：" + text
		}
		return wbContractRow{Text: text}
	}
	return wbContractRow{ID: head, Text: text}
}

// parseWBPlanStep 解析「- [x] S1 步骤（in_progress）
// （契约 D1,A1） — 验收：… — 证据：…」:验收/证据按宿主
// 写入顺序切尾段,状态/契约只认尾部括号组,步骤正文里
// 的普通括号不误剥。
func parseWBPlanStep(t string) (wbPlanStepRow, bool) {
	var step wbPlanStepRow
	if !strings.HasPrefix(t, "- [") || len(t) < 6 || t[4] != ']' {
		return step, false
	}
	done := t[3] == 'x' || t[3] == 'X'
	rest := strings.TrimSpace(t[5:])
	if i := strings.Index(rest, " — 证据："); i >= 0 {
		step.Evidence = strings.TrimSpace(rest[i+len(" — 证据："):])
		rest = strings.TrimSpace(rest[:i])
	}
	if i := strings.Index(rest, " — 验收："); i >= 0 {
		step.Acceptance = strings.TrimSpace(rest[i+len(" — 验收："):])
		rest = strings.TrimSpace(rest[:i])
	}
	for strings.HasSuffix(rest, "）") {
		open := strings.LastIndex(rest, "（")
		if open < 0 {
			break
		}
		inner := rest[open+len("（") : len(rest)-len("）")]
		switch {
		case strings.HasPrefix(inner, "契约 "):
			step.Refs = strings.ReplaceAll(
				strings.TrimSpace(inner[len("契约 "):]), ",", "·")
		case inner == "pending" || inner == "in_progress" ||
			inner == "blocked" || inner == "completed":
			step.Status = inner
		default:
			goto tailDone
		}
		rest = strings.TrimSpace(rest[:open])
	}
tailDone:
	if done {
		step.Status = "completed"
	} else if step.Status == "" {
		step.Status = "pending"
	}
	step.Content = rest
	if sp := strings.Index(rest, " "); sp > 0 && isWBStepID(rest[:sp]) {
		step.ID = rest[:sp]
		step.Content = strings.TrimSpace(rest[sp:])
	}
	return step, step.Content != ""
}

// isWBStepID 判断步骤行首 token 是否像步 id(S1/step-2):
// 字母开头、数字结尾的短 ASCII token。
func isWBStepID(tok string) bool {
	if len(tok) < 2 || len(tok) > 12 {
		return false
	}
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		digit := c >= '0' && c <= '9'
		switch {
		case i == 0 && !letter:
			return false
		case i == len(tok)-1 && !digit:
			return false
		case !letter && !digit && c != '-' && c != '_':
			return false
		}
	}
	return true
}

// workbenchPlanRetained 画 plan 页签结构化正文:契约分段
// (目标/交付/验收/修订/边界)行式+计划进度行式,证据折叠。
func (br *chatShellBridge) workbenchPlanRetained(u *UI,
	tk *ui.Signal[*theme.Tokens], snap *chatShellSnapshot,
	doc wbPlanDoc) {
	ui.Column().Style(
		s.Width(s.Fill), s.Gap(spaceXL), s.Justify(s.Start),
	).Children(func() {
		if doc.Goal != "" {
			br.wbSection(tk, "目标", func() {
				ui.Text(doc.Goal).Style(
					s.FontSize(13), s.LineHeight(1.55),
					s.Width(s.Fill),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.Text
					}))
			})
		}
		if len(doc.Deliverables) > 0 {
			br.wbSection(tk, "交付", func() {
				br.wbContractRows(tk, doc.Deliverables)
			})
		}
		if len(doc.Acceptance) > 0 {
			br.wbSection(tk, "验收", func() {
				br.wbContractRows(tk, doc.Acceptance)
			})
		}
		if len(doc.Amendments) > 0 {
			br.wbSection(tk, "修订", func() {
				for _, a := range doc.Amendments {
					ui.Text(a).Style(
						s.FontSize(fontCaption), s.LineHeight(1.5),
						s.Width(s.Fill),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextSecondary
						}))
				}
			})
		}
		if len(doc.Boundaries) > 0 {
			br.wbSection(tk, "边界", func() {
				ui.Column().Style(s.Width(s.Fill)).Children(func() {
					for i, b := range doc.Boundaries {
						if i > 0 {
							rkit.Divider(tk)
						}
						ui.Row().Style(
							s.Gap(spaceMD), s.Align(s.Start),
							s.Width(s.Fill), s.PaddingY(spaceMD),
						).Children(func() {
							ui.Row().Style(
								s.Padding(s.Pad(5, 0, 0, 0)),
								s.NoShrink(true),
							).Children(func() {
								rowDot(tk, rowToneGray)
							})
							ui.Text(b).Style(
								s.FontSize(13), s.LineHeight(1.5),
								s.Grow(1), s.MinWidth(0),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color {
									return t.Text
								}))
						})
					}
				})
			})
		}
		head := "计划进度"
		if doc.Progress != "" {
			head += " " + doc.Progress
		}
		br.wbSection(tk, head, func() {
			if len(doc.Steps) == 0 {
				note := "（暂无步骤）"
				if doc.NoPlan {
					note = "（尚未制定计划）"
				}
				ui.Text(note).Style(s.FontSize(13),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
				return
			}
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				for i, step := range doc.Steps {
					if i > 0 {
						rkit.Divider(tk)
					}
					br.wbStepRow(u, tk, snap, step)
				}
			})
		})
		if doc.Extra != "" {
			markdownRetained(tk, doc.Extra,
				markdownProps{Variant: markdownChat})
		}
	})
}

// wbSection 是工作台分段:段头(标题+发丝线)+段体。
func (br *chatShellBridge) wbSection(tk *ui.Signal[*theme.Tokens],
	title string, body func()) {
	ui.Column().Style(
		s.Width(s.Fill), s.Gap(spaceMD), s.Justify(s.Start),
	).Children(func() {
		sectionHeadRow(tk, title, "", nil)
		body()
	})
}

// wbContractRows 画交付/验收行:id 灰小字定宽列+正文换行,
// 发丝分隔,不拼纯文本墙。
func (br *chatShellBridge) wbContractRows(tk *ui.Signal[*theme.Tokens],
	rows []wbContractRow) {
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		for i, row := range rows {
			if i > 0 {
				rkit.Divider(tk)
			}
			ui.Row().Style(
				s.Gap(spaceMD), s.Align(s.Start),
				s.Width(s.Fill), s.PaddingY(spaceMD),
			).Children(func() {
				if row.ID != "" {
					ui.Text(row.ID).Style(
						s.FontSize(fontCaption), s.SingleLine(true),
						s.NoShrink(true), s.MinWidth(24),
						s.Padding(s.Pad(2, 0, 0, 0)),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
				}
				ui.Text(row.Text).Style(
					s.FontSize(13), s.LineHeight(1.5),
					s.Grow(1), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.Text
					}))
			})
		}
	})
}

// wbStepRow 画计划进度一步:状态点+id+步骤省略+状态,
// 契约/验收/证据折叠页内展开(长证据不摊墙)。
func (br *chatShellBridge) wbStepRow(u *UI,
	tk *ui.Signal[*theme.Tokens], snap *chatShellSnapshot,
	step wbPlanStepRow) {
	key := snap.WorkbenchDir + "\x00" + step.ID + "\x00" + step.Content
	open := snap.WorkbenchStepOpen[key]
	hasDetail := step.Refs != "" || step.Acceptance != "" ||
		step.Evidence != ""
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		ui.Row().Style(
			s.Gap(spaceMD), s.Align(s.Center),
			s.Width(s.Fill), s.PaddingY(spaceMD),
		).Children(func() {
			rowDot(tk, step.tone())
			if step.ID != "" {
				ui.Text(step.ID).Style(
					s.FontSize(fontCaption), s.SingleLine(true),
					s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			}
			ui.Text(step.Content).Style(
				s.FontSize(13), s.SingleLine(true),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.Text
				}))
			ui.Text(step.statusText()).Style(
				s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
			if hasDetail {
				name := step.ID
				if name == "" {
					name = step.Content
				}
				label, text := "展开工作台证据 "+name, "证据 ›"
				if open {
					label, text = "收起工作台证据 "+name, "收起 ‹"
				}
				textAction(tk, label, text, func() {
					if u.workbenchStepOpen == nil {
						u.workbenchStepOpen = map[string]bool{}
					}
					u.workbenchStepOpen[key] = !open
					br.inv()
				})
			}
		})
		if open {
			if step.Refs != "" {
				br.wbStepDetail(tk, "契约", step.Refs)
			}
			if step.Acceptance != "" {
				br.wbStepDetail(tk, "验收", step.Acceptance)
			}
			if step.Evidence != "" {
				br.wbStepDetail(tk, "证据", step.Evidence)
			}
		}
	})
}

// wbStepDetail 是步骤展开明细行:标签列+正文换行,缩进
// 对齐步骤列。
func (br *chatShellBridge) wbStepDetail(tk *ui.Signal[*theme.Tokens],
	label, text string) {
	ui.Row().Style(
		s.Gap(spaceLG), s.Align(s.Start), s.Width(s.Fill),
		s.Padding(s.Pad(0, 0, spaceMD, 12)),
	).Children(func() {
		ui.Text(label).Style(
			s.FontSize(fontCaption), s.SingleLine(true),
			s.NoShrink(true), s.Padding(s.Pad(1, 0, 0, 0)),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextTertiary
			}))
		ui.Text(text).Style(
			s.FontSize(fontCaption), s.LineHeight(1.5),
			s.Grow(1), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
	})
}
