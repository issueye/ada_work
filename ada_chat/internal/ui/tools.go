package ui

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/code"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/markdown"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/components"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
)

func toolIcon(name string) *mui.SVG {
	switch name {
	case "run_shell":
		return lucide.Terminal()
	case "read_file":
		return lucide.FileText()
	case "write_file", "edit_file":
		return lucide.Pencil()
	case "search_files":
		return lucide.Search()
	case "list_dir":
		return lucide.Folder()
	case "image_read", "image_info":
		return lucide.Image()
	case "image_edit":
		return lucide.ImagePlus()
	}
	return lucide.Wrench()
}

// toolByID 在一轮回答里找到卡片对应的调用，供按 Part 顺序渲染使用。
func toolByID(m *app.Message, id string) *app.ToolCall {
	for _, call := range m.Tools {
		if call.ID == id {
			return call
		}
	}
	return nil
}

// toolKey 让同一轮里不同工具的折叠状态互不影响。
func toolKey(call *app.ToolCall) string {
	if call.ID != "" {
		return "tool:" + call.ID
	}
	return "tool:" + call.Name
}

// toolPrimaryKeys 是每个工具最该露在外面的那个参数:一行标题里能看懂的
// 就是它(命令、路径、模式…),其余参数仍然只在展开后显示。
var toolPrimaryKeys = []string{
	"command", "cmd", "path", "file", "pattern", "query", "url", "name", "id", "preset",
}

// toolParamLine 把调用参数压成一行,跟在工具名后面。
//
// 只取**主参数**:run_shell 露出它自己声明的 title(旧记录没有 title 才回退命令),
// 读写露出路径。没有主参数的插件工具按 k=v 平铺(最多三个标量),这样新工具
// 不加配置也能看得懂。
// 值里的换行与连续空白压成单个空格——标题是一行,换行会把后面的状态挤走。
func toolParamLine(call *app.ToolCall) string {
	if call == nil || strings.TrimSpace(call.Args) == "" {
		return ""
	}
	args := parseToolArgs(call.Args)
	if args == nil {
		return ""
	}
	// title 是给模型用的卡片标题（新调用必传），不是要执行的命令；只对声明了该参数的
	// run_shell 生效，避免其他工具碰巧有 title 字段就被改了卡片摘要。
	if call.Name == "run_shell" {
		if title, ok := scalarArg(args["title"]); ok && title != "" {
			return title
		}
	}
	for _, key := range toolPrimaryKeys {
		if v, ok := scalarArg(args[key]); ok && v != "" {
			return v
		}
	}
	// 没有主参数:按字段名排序平铺,拼成「k=v」——顺序稳定,同一工具每次一样。
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, 3)
	for _, k := range keys {
		if len(parts) == 3 {
			parts = append(parts, "…")
			break
		}
		v, ok := scalarArg(args[k])
		if !ok || v == "" {
			continue
		}
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, ", ")
}

// scalarArg 把参数值转成一行文本;对象/数组这类结构不展开(展开会把标题撑爆)。
func scalarArg(v any) (string, bool) {
	switch value := v.(type) {
	case string:
		return collapseSpace(value), true
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(value), true
	default:
		return "", false
	}
}

// collapseSpace 把换行与连续空白压成单个空格,并砍掉超长的值:
// 标题只显示一行,真正的完整参数在展开的卡片里。
func collapseSpace(s string) string {
	const maxRunes = 200
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return s
}

// ToolParamLineForTest 暴露给外部测试的薄包装:只测「参数压成一行」这一件事,
// 不必为了断言标题文本去搭整套界面。
func ToolParamLineForTest(call *app.ToolCall) string { return toolParamLine(call) }

// toolCard 是对话里的一次工具调用：一行标题（工具名、参数、状态、耗时）,
// 展开后是参数和结果。
//
// 工具是「过程」:默认只留一行低对比度的标题,不套外框、不用卡片底色;展开后的参数/结果
// 也走无边框样式,避免每次调用都在对话里砸出一个方块。
func (u *UI) toolCard(c *mui.Context, tk *theme.Tokens, m *app.Message, call *app.ToolCall, readOnly bool) {
	change, hasChange := toolChangeFor(call)
	p := mui.CollapsibleBase(c.Key(toolKey(call)), &call.Open)
	tr := p.Trigger.Label(call.Name).Row().FillWidth().AlignSelf(mui.Stretch).Padding(spaceXS, processPadX).Gap(processGap).
		AlignItems(mui.Center).Cursor(mui.CursorPointer).Unselectable()
	hovered := tr.Hovered()
	if hovered {
		tr.Background(tk.PrimaryFillQuaternary).Radius(tk.BorderRadiusSM)
	}
	tr.Children(func() {
		rowIcon(c, tk, toolIcon(call.Name), tk.TextTertiary, call.Open, hovered)
		mui.Text(c, call.Name).FontSize(12).FontWeight(500).TextColor(tk.TextSecondary).
			AlignSelf(mui.Center).Shrink(0)
		// 参数平铺在工具名后面(DSH 的形态):它是最能说明「这次干了什么」的信息,
		// 不该只在展开后才看得到。占满剩余宽度,放不下时由 SingleLine 收成省略号。
		if param := toolParamLine(call); param != "" {
			mui.Text(c, param).FontSize(fontCaption).TextColor(tk.TextTertiary).AlignSelf(mui.Center).
				SingleLine().Grow(1).Shrink(1).Basis(0).MinWidth(0)
		}
		if hasChange {
			if stat := change.statText(); stat != "" {
				mui.Text(c, stat).FontSize(fontCaption).TextColor(tk.TextTertiary).
					AlignSelf(mui.Center).Shrink(0)
			}
		}
		// 不再留 Spacer:参数占满剩余宽度,状态与耗时自然落到行尾;
		// 两者都 Grow 时会把空档对半分,长参数反而更早被截断。
		toolStatus(c, tk, call)
		if took := toolTook(call); took != "" {
			mui.Text(c, took).FontSize(fontCaption).TextColor(tk.TextTertiary).AlignSelf(mui.Center)
		}
	})
	p.Panel(func() {
		// 展开后的参数/结果是卡片:(收起时只有一行标题,展开才有框)。
		card := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined}).FillWidth()
		card.Background(tk.PrimaryFillQuaternary)
		card.Children(func() {
			// 内容限高并在内部滚动:工具结果可能是整页 HTML,不能让卡片顶穿整条对话。
			mui.Scroll(c).MaxHeight(320).MaxWidthPercent(100).Children(func() {
				mui.Column(c).Padding(spaceLG, space10, space10, space10).Gap(spaceMD).Children(func() {
					if hasChange {
						toolChangeView(c, tk, change)
					} else {
						mui.Text(c, "参数").FontSize(fontCaption).FontWeight(600).TextColor(tk.TextTertiary)
						// 参数先做 BOM/换行清洗与缩进；很长的单行 JSON 用可折行代码块。
						code.Highlighter(c, prettyToolArgs(call.Args), code.HighlighterProps{
							Language: "json", Variant: code.Borderless, HideLanguage: true,
							Wrap: true, FontSize: 12,
						})
					}
					if !readOnly {
						if d, ok := parseSubagentDetails(call.Details); ok {
							label := "查看子会话"
							if call.State == app.ToolRunning {
								label = "查看运行中的子会话"
							}
							if kit.Button(c, label, action.ButtonProps{Size: theme.Small}).Clicked() {
								u.openSubagent(u.App.ActiveID, m.ID, call.ID, d)
								c.Invalidate()
							}
						}
					}
					if call.State == app.ToolRunning {
						// 长任务的运行期摘要(例如子代理的步数/工具数)直接显示出来,
						// 用户不展开抽屉也能看到进展。
						if text := strings.TrimSpace(call.Result); text != "" {
							mui.Text(c, text).FontSize(fontCaption).TextColor(tk.TextSecondary).SingleLine()
						}
						return
					}
					mui.Text(c, "结果").FontSize(fontCaption).FontWeight(600).TextColor(tk.TextTertiary).Margin(spaceSM, 0, 0, 0)
					if call.State == app.ToolFailed {
						// Onevra 没有独立 Alert 盒子;失败结果用 Onevra Text 放进
						// 暖色危险淡底描边卡片,保留完整、可选择的输出。
						mui.Column(c).FillWidth().Gap(spaceSM).Padding(space10, spaceXL).Radius(design.RadiusCard).
							Background(tk.ErrorBg).Border(1, tk.ErrorBorder).Children(func() {
							components.Text(c, "工具没有跑完").FontSize(fontCaption).FontWeight(600).TextColor(tk.Error)
							failedText, _ := normalizeToolText(call.Result)
							components.Text(c, strings.TrimSpace(failedText)).FontSize(fontCaption).LineHeight(1.55).TextColor(tk.Error)
						})
						return
					}
					toolResultView(c, tk, call.Result)
				})
			})
			// 读图结果放在这张工具卡内、滚动区之外:展开卡片就能看到缩略图，
			// 不会被参数/结果的长文本挤出内部滚动视口。
			if len(call.Images) > 0 {
				mui.Column(c).FillWidth().Padding(0, space10, space10, space10).Children(func() {
					u.toolImageStrip(c, tk, call.Images)
				})
			}
		})
	})
}

// toolStatus 是工具状态的低对比度标签:运行中带 spinner,失败才用错误色。
func toolStatus(c *mui.Context, tk *theme.Tokens, call *app.ToolCall) {
	switch call.State {
	case app.ToolRunning:
		// Spin 自带 AlignSelf(Start);在居中行里要改回 Center,否则会和文字错位。
		kit.Spin(c, feedback.SpinProps{CustomSize: 11}, nil).AlignSelf(mui.Center)
		mui.Text(c, "运行中").FontSize(fontCaption).TextColor(tk.TextSecondary)
	case app.ToolFailed:
		mui.Text(c, "失败").FontSize(fontCaption).TextColor(tk.Error)
	default:
		mui.Text(c, "已完成").FontSize(fontCaption).TextColor(tk.TextTertiary)
	}
}

func toolTook(call *app.ToolCall) string {
	if call.State == app.ToolRunning {
		return ""
	}
	if call.Took <= 0 {
		return ""
	}
	if call.Took < time.Second {
		return strconv.Itoa(int(call.Took/time.Millisecond)) + "ms"
	}
	return strconv.FormatFloat(call.Took.Seconds(), 'f', 1, 64) + "s"
}

// toolChangeView 画 write_file / edit_file 的变更预览：一行汇总 + 可选 BOM/
// 换行提示 + 带红绿语义底色的逐行 diff。不再把整份 content 当 JSON 转义串展示。
func toolChangeView(c *mui.Context, tk *theme.Tokens, change toolChangeInfo) {
	label := "变更"
	if change.Write {
		label = "文件内容"
	}
	mui.Row(c).FillWidth().AlignItems(mui.Center).Gap(spaceSM).Children(func() {
		mui.Text(c, label).FontSize(fontCaption).FontWeight(600).TextColor(tk.TextTertiary)
		if change.All {
			mui.Text(c, "全部替换").FontSize(fontCaption).TextColor(tk.TextTertiary)
		}
		if change.Path != "" {
			mui.Text(c, change.Path).FontSize(fontCaption).TextColor(tk.TextTertiary).
				SingleLine().Grow(1).Shrink(1).Basis(0).MinWidth(0)
		}
		if change.Added > 0 {
			mui.Text(c, "+"+strconv.Itoa(change.Added)).FontSize(fontCaption).TextColor(tk.SuccessText).Shrink(0)
		}
		if change.Removed > 0 {
			mui.Text(c, "−"+strconv.Itoa(change.Removed)).FontSize(fontCaption).TextColor(tk.Error).Shrink(0)
		}
	})
	if change.HasBOM {
		toolBOMNotice(c, tk)
	}
	if change.OnlyNewlineDiff {
		mui.Text(c, "仅 CRLF / LF 换行差异；预览已统一为 LF，文本内容没有变化。").
			FontSize(fontCaption).TextColor(tk.TextTertiary)
		return
	}
	if change.Added == 0 && change.Removed == 0 {
		mui.Text(c, "没有可显示的内容变化。").FontSize(fontCaption).TextColor(tk.TextTertiary)
		return
	}
	if len(change.Lines) > 0 {
		toolDiffView(c, tk, change.Lines)
	}
}

func toolBOMNotice(c *mui.Context, tk *theme.Tokens) {
	mui.Text(c, "含 UTF-8 BOM（EF BB BF）· 仅预览已去除，不改变实际内容。").
		FontSize(fontCaption).TextColor(tk.TextTertiary)
}

// toolDiffView 是逐行 diff 的公共外观：新增 SuccessBg / 删除 ErrorBg，
// 上下文走容器底；内容等宽、可折行，长文件最多显示 toolDiffMaxLines 行。
func toolDiffView(c *mui.Context, tk *theme.Tokens, lines []toolDiffLine) {
	box := mui.Column(c).FillWidth().Clip().Radius(tk.BorderRadiusSM).Border(1, tk.BorderSecondary)
	box.Children(func() {
		for _, line := range lines {
			switch line.Kind {
			case '~', '@':
				mui.Row(c).FillWidth().Background(tk.BgContainer).Padding(spaceXS, spaceSM).Children(func() {
					mui.Text(c, line.Text).Font("monospace").FontSize(fontCaption).TextColor(tk.TextTertiary).
						FillWidth().LineHeight(1.5)
				})
			default:
				bg := tk.BgContainer
				sign, signColor := " ", tk.TextTertiary
				text := line.Text
				if line.Kind == '+' {
					bg, sign, signColor = tk.SuccessBg, "+", tk.SuccessText
				} else if line.Kind == '-' {
					bg, sign, signColor = tk.ErrorBg, "−", tk.Error
				}
				if text == "" {
					text = " "
				}
				mui.Row(c).FillWidth().AlignItems(mui.Start).Gap(spaceSM).Background(bg).
					Padding(spaceXS, spaceSM).Children(func() {
					mui.Text(c, sign).Font("monospace").FontSize(fontCaption).FontWeight(600).
						TextColor(signColor).Shrink(0)
					mui.Text(c, text).Font("monospace").FontSize(fontCaption).TextColor(tk.Text).
						Grow(1).Basis(0).MinWidth(0).LineHeight(1.5)
				})
			}
		}
	})
}

// toolResultView 按结果形态排：统一 diff → 逐行红绿 diff；普通多行输出 →
// 等宽代码块（保留换行，不再被 Markdown 把单行换行折成空格）；短文本/带
// Markdown 结构的报告仍走原来的 Markdown 渲染。
func toolResultView(c *mui.Context, tk *theme.Tokens, raw string) {
	text, hadBOM := normalizeToolText(raw)
	text = strings.TrimSpace(text)
	if text == "" {
		mui.Text(c, "（无输出）").FontSize(fontCaption).TextColor(tk.TextTertiary)
		return
	}
	if hadBOM {
		toolBOMNotice(c, tk)
	}
	if toolResultLooksLikeDiff(text) {
		toolDiffView(c, tk, toolResultDiffLines(text))
		return
	}
	if strings.Contains(text, "\n") && !toolResultPrefersMarkdown(text) {
		lang := ""
		if json.Valid([]byte(strings.TrimSpace(text))) {
			lang = "json"
		}
		code.Highlighter(c, text, code.HighlighterProps{
			Language: lang, Variant: code.Filled, HideLanguage: true, Wrap: true, FontSize: 12,
		})
		return
	}
	markdownView(c, text, markdown.MarkdownProps{Variant: markdown.Chat, FontSize: 12})
}

// toolResultPrefersMarkdown 只在结果确实带 Markdown 结构时才按报告排版，
// 避免把 shell 输出里的单换行当成段落空格。
func toolResultPrefersMarkdown(s string) bool {
	bullets, tableRows := 0, 0
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "# ") || strings.HasPrefix(t, "## ") || strings.HasPrefix(t, "### ") ||
			strings.HasPrefix(t, "> ") || strings.HasPrefix(t, "```") {
			return true
		}
		if strings.HasPrefix(t, "|") {
			tableRows++
			if tableRows >= 2 {
				return true
			}
		}
		if strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") || toolOrderedListItem(t) {
			bullets++
			if bullets >= 2 {
				return true
			}
		}
	}
	return false
}

func toolOrderedListItem(t string) bool {
	i := 0
	for i < len(t) && t[i] >= '0' && t[i] <= '9' {
		i++
	}
	return i > 0 && i+1 < len(t) && (t[i] == '.' || t[i] == ')') && t[i+1] == ' '
}
