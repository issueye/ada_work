package ui

// 产出文件可点开(设计稿批1):机器人结论里文件名内联链接、
// 结论下方「产出文件」清单行常显 打开/定位/复制路径,任意
// 文件引用(结论链接/清单行/改动段/运行记录)右键出窗口内
// 自绘菜单(打开文件/在文件夹中显示/复制路径/在产出页签
// 预览)。数据来源只认汇报已有记录:Artifacts(宿主判定产物)
// + Changes 里的交付类文件(文档/表格/压缩包/可执行/图片等,
// 普通源码只进详情改动段不冒充产出);不额外调模型、不编造。
// 路径解析安全口径:相对路径只相对机器人工作区与任务工作台
// 解析(存在者优先),逃逸两根的相对路径不解析、明示已不存在;
// 绝对路径只认真实存在的文件。已删文件置灰标「已不存在」,
// 打开/定位/预览禁用,不假装可打开。单击=系统默认应用打开。

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// outputFileSnap 是一枚产出/改动文件引用的展示快照。
// Path 是解析后的绝对路径(未解析/不存在时为空或候选路径,
// 只作复制路径用);Exists 以解析当刻 stat 为准。
type outputFileSnap struct {
	Raw     string // 汇报里的原始引用
	Name    string // 文件名
	Display string // 清单行第二行:相对工作区/工作台的路径或原样
	Path    string // 解析后绝对路径(不存在时为候选,不保证在盘)
	Exists  bool
	IsDir   bool
	Size    int64
	ModTime time.Time
	Ext     string // 小写扩展名(无点),徽标用
}

// outputExts 是交付类扩展名:Changes 里只有这些进产出清单
// (与 app.isArtifactPath 同源思路,补文档类;源码不算产出)。
var outputExts = map[string]bool{
	"md": true, "markdown": true, "txt": true, "html": true,
	"htm": true, "csv": true, "tsv": true, "pdf": true,
	"doc": true, "docx": true, "xls": true, "xlsx": true,
	"ppt": true, "pptx": true, "zip": true, "tar": true,
	"gz": true, "7z": true, "rar": true, "exe": true,
	"dmg": true, "msi": true, "apk": true, "png": true,
	"jpg": true, "jpeg": true, "gif": true, "svg": true,
	"webp": true, "mp3": true, "wav": true, "mp4": true,
	"mov": true,
}

// previewExts 是可在工作台只读预览的文本类扩展名。
var previewExts = map[string]bool{
	"md": true, "markdown": true, "txt": true, "json": true,
	"log": true, "csv": true, "tsv": true, "html": true,
	"htm": true, "xml": true, "yaml": true, "yml": true,
	"toml": true, "go": true, "ts": true, "tsx": true,
	"js": true, "jsx": true, "py": true, "rs": true,
	"java": true, "c": true, "h": true, "cpp": true,
	"css": true, "sh": true, "bat": true, "ps1": true,
	"sql": true, "ini": true, "cfg": true, "": true,
}

func fileExtOf(name string) string {
	ext := path.Ext(strings.ReplaceAll(name, "\\", "/"))
	return strings.ToLower(strings.TrimPrefix(ext, "."))
}

// isOutputLike 判断改动文件是不是交付类(进产出清单)。
func isOutputLike(raw string) bool {
	lower := strings.ToLower(strings.ReplaceAll(raw, "\\", "/"))
	if strings.Contains(lower, "your_files/") ||
		strings.Contains(lower, "/dist/") ||
		strings.HasPrefix(lower, "dist/") {
		return true
	}
	return outputExts[fileExtOf(raw)]
}

func isURLRef(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "mailto:")
}

// cleanFileRef 去掉引用外围的反引号/引号/尾随标点。
func cleanFileRef(raw string) string {
	v := strings.TrimSpace(raw)
	v = strings.Trim(v, "`\"'“”‘’")
	v = strings.TrimRight(v, "，。；、,;")
	return strings.TrimSpace(v)
}

// resolveOutputFile 把汇报里的文件引用解析成展示快照。
// workspace 是机器人有效工作区,workbench 是任务工作台目录。
func resolveOutputFile(raw, workspace, workbench string) outputFileSnap {
	ref := cleanFileRef(raw)
	f := outputFileSnap{Raw: ref}
	slash := strings.ReplaceAll(ref, "\\", "/")
	f.Name = path.Base(slash)
	if f.Name == "." || f.Name == "/" {
		f.Name = ref
	}
	f.Ext = fileExtOf(f.Name)
	f.Display = ref
	if ref == "" || isURLRef(ref) {
		return f
	}
	stat := func(p string) bool {
		st, err := os.Stat(p)
		if err != nil {
			return false
		}
		f.Path, f.Exists, f.IsDir = p, true, st.IsDir()
		f.Size, f.ModTime = st.Size(), st.ModTime()
		return true
	}
	if filepath.IsAbs(ref) {
		clean := filepath.Clean(ref)
		f.Path = clean
		f.Display = displayRelPath(clean, workspace, workbench)
		stat(clean)
		return f
	}
	// 相对路径:工作区优先、工作台次之,存在者胜;都不存在时
	// 候选认工作区拼接(复制路径仍有落点),Exists=false 明示。
	rel := filepath.Clean(filepath.FromSlash(slash))
	escapes := rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
	var candidates []string
	for _, root := range []string{workspace, workbench} {
		if strings.TrimSpace(root) == "" {
			continue
		}
		candidates = append(candidates, filepath.Join(root, rel))
	}
	if escapes {
		// 逃逸工作区/工作台的相对引用不解析:不拿汇报文本当
		// 任意路径打开入口,置灰明示。
		f.Display = ref
		return f
	}
	for _, cand := range candidates {
		if stat(cand) {
			f.Display = displayRelPath(cand, workspace, workbench)
			return f
		}
	}
	if len(candidates) > 0 {
		f.Path = candidates[0]
		f.Display = displayRelPath(candidates[0], workspace, workbench)
	}
	return f
}

// displayRelPath 把绝对路径压成相对工作区/工作台的展示形;
// 都不在两根下时原样返回。
func displayRelPath(abs string, roots ...string) string {
	for _, root := range roots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		rel, err := filepath.Rel(root, abs)
		if err == nil && rel != ".." &&
			!strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(rel)
		}
	}
	return abs
}

// outputFilesOf 折算一轮的产出文件清单:Artifacts 文件类全收
// (宿主已判定),Changes 只收交付类;按解析路径/原引用去重。
// URL 产物不进文件清单(结论里仍是普通链接)。
func outputFilesOf(r *app.ExecReport, workspace, workbench string) []outputFileSnap {
	if r == nil {
		return nil
	}
	var out []outputFileSnap
	seen := map[string]bool{}
	add := func(raw string) {
		ref := cleanFileRef(raw)
		if ref == "" || isURLRef(ref) {
			return
		}
		f := resolveOutputFile(ref, workspace, workbench)
		key := f.Path
		if key == "" {
			key = "raw:" + ref
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, f)
	}
	for _, a := range r.Artifacts {
		add(a)
	}
	for _, c := range r.Changes {
		if isOutputLike(c) {
			add(c)
		}
	}
	return out
}

// sessionOutputsOf 折算本会话产出文件清单(检查器产出页签,
// 批2):全部轮次汇报的产出聚合,按解析路径/原引用去重,
// 新轮次在前(同文件以最新一轮的快照为准)。口径与结论下
// 清单同源(outputFilesOf),不额外调模型、不编造。
func (u *UI) sessionOutputsOf(sess *app.Session) []outputFileSnap {
	if sess == nil {
		return nil
	}
	workspace, workbench := "", ""
	if bot := u.botForSession(sess); bot != nil {
		workspace = u.App.EffectiveWorkspace(bot)
	}
	workbench = u.App.TaskWorkbenchDir(sess.BotID, sess.ID)
	var out []outputFileSnap
	seen := map[string]bool{}
	for i := len(sess.Messages) - 1; i >= 0; i-- {
		m := sess.Messages[i]
		if m == nil || m.Report == nil {
			continue
		}
		for _, f := range outputFilesOf(m.Report, workspace, workbench) {
			key := f.Path
			if key == "" {
				key = "raw:" + f.Raw
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, f)
		}
	}
	return out
}

// changeFilesOf 折算改动段全部文件行(详情弹窗用,批3)。
func changeFilesOf(r *app.ExecReport, workspace, workbench string) []outputFileSnap {
	if r == nil {
		return nil
	}
	var out []outputFileSnap
	seen := map[string]bool{}
	for _, c := range r.Changes {
		ref := cleanFileRef(c)
		if ref == "" || isURLRef(ref) {
			continue
		}
		f := resolveOutputFile(ref, workspace, workbench)
		key := f.Path
		if key == "" {
			key = "raw:" + ref
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	return out
}

// fileSizeLabel 文件大小人读形(清单行/工作台底栏共用)。
func fileSizeLabel(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fileSizeNum(float64(n)/1024) + " KB"
	case n < 1024*1024*1024:
		return fileSizeNum(float64(n)/(1024*1024)) + " MB"
	default:
		return fileSizeNum(float64(n)/(1024*1024*1024)) + " GB"
	}
}

func fileSizeNum(v float64) string {
	s := strconv.FormatFloat(v, 'f', 1, 64)
	return strings.TrimSuffix(s, ".0")
}

// fileModLabel 修改时间短标:刚刚/N 分钟前/HH:MM/日期。
func fileModLabel(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "刚刚"
	case d < time.Hour:
		return fmt.Sprintf("%d 分钟前", int(d.Minutes()))
	case t.Year() == now.Year() && t.YearDay() == now.YearDay():
		return t.Format("15:04")
	default:
		return t.Format("01-02 15:04")
	}
}

// fileMenuItems 是文件引用右键菜单项(窗口内自绘,同侧栏
// attachContextMenu 口径):已不存在时打开/定位/预览禁用,
// 复制路径保留(记录仍可核对);非文本类预览禁用。
func fileMenuItems(f outputFileSnap) []menuItemSnap {
	return []menuItemSnap{
		{Key: "open", Label: "打开文件", Disabled: !f.Exists},
		{Key: "reveal", Label: "在文件夹中显示", Disabled: !f.Exists},
		{Key: "copy", Label: "复制路径"},
		{Key: "divider", Divider: true},
		{Key: "preview", Label: "在产出页签预览",
			Disabled: !f.Exists || f.IsDir || !previewExts[f.Ext]},
	}
}

// fileOpenCommand 拼系统默认应用打开/在文件夹中显示命令。
// 纯函数供守卫测试;path 恒为单个参数,不经 shell 拼接。
func fileOpenCommand(goos, p string, reveal bool) (string, []string) {
	switch goos {
	case "windows":
		if reveal {
			return "explorer", []string{"/select," + p}
		}
		return "rundll32", []string{"url.dll,FileProtocolHandler", p}
	case "darwin":
		if reveal {
			return "open", []string{"-R", p}
		}
		return "open", []string{p}
	default:
		if reveal {
			return "xdg-open", []string{filepath.Dir(p)}
		}
		return "xdg-open", []string{p}
	}
}

// openOutputFile 用系统默认应用打开(或定位)文件;不存在/
// 失败明示 toast,不假装成功。hostCtx 可为 nil(测试)。
func (u *UI) openOutputFile(c *hostui.Context, f outputFileSnap, reveal bool) {
	if !f.Exists || f.Path == "" {
		hostui.ShowToast(c, hostui.ToastProps{
			Title: "文件已不存在", Description: f.Name + " 已被移动或删除，仅保留记录",
			Type: hostui.ToastWarning,
		})
		return
	}
	// 打开前复查:快照与点击之间文件可能已被删。
	if _, err := os.Stat(f.Path); err != nil {
		hostui.ShowToast(c, hostui.ToastProps{
			Title: "文件已不存在", Description: f.Name + " 已被移动或删除，仅保留记录",
			Type: hostui.ToastWarning,
		})
		return
	}
	name, args := fileOpenCommand(runtime.GOOS, f.Path, reveal)
	if err := exec.Command(name, args...).Start(); err != nil {
		verb := "打开"
		if reveal {
			verb = "定位"
		}
		hostui.ShowToast(c, hostui.ToastProps{
			Title: verb + "失败", Description: err.Error(),
			Type: hostui.ToastWarning,
		})
	}
}

// previewOutputFile 在检查器产出页签只读预览该文件(复用
// 工作台 body):工作台四文件选对应页签,其余文件走预览
// 覆盖态。信息架构批1 起入口改道检查器,不再另起停靠列。
func (u *UI) previewOutputFile(f outputFileSnap) {
	if !f.Exists || f.Path == "" {
		return
	}
	u.openInspector(inspectorTabOutput)
	if sess := u.App.Current(); sess != nil {
		dir := u.App.TaskWorkbenchDir(sess.BotID, sess.ID)
		if dir != "" && filepath.Dir(f.Path) == dir {
			for _, name := range app.TaskWorkbenchFiles {
				if f.Name == name {
					u.workbenchFile = name
					u.workbenchPreview = ""
					return
				}
			}
		}
	}
	u.workbenchPreview = f.Path
}

// fileMenuAction 执行文件右键菜单动作(清单/改动/运行记录/
// 结论链接共用)。
func (u *UI) fileMenuAction(c *hostui.Context, f outputFileSnap, key string) {
	switch key {
	case "open":
		u.openOutputFile(c, f, false)
	case "reveal":
		u.openOutputFile(c, f, true)
	case "copy":
		p := f.Path
		if p == "" {
			p = f.Raw
		}
		if c != nil {
			c.WriteClipboard(p)
		}
	case "preview":
		u.previewOutputFile(f)
	}
}

// attachFileMenu 给元素挂文件引用右键菜单(自绘)。
func (u *UI) attachFileMenu(el ui.Element, c *hostui.Context, f outputFileSnap) {
	attachContextMenu(el, fileMenuItems(f), func(key string) {
		u.fileMenuAction(c, f, key)
		u.chatInv()
	})
}

// linkifyConclusion 把结论里出现的产出文件名/路径替换成
// markdown 内联链接 [名](ada-file:N),N 是清单下标;已在
// 链接/代码段里的不重复包。无产出时原样返回。
func linkifyConclusion(text string, files []outputFileSnap) string {
	if text == "" || len(files) == 0 {
		return text
	}
	type cand struct {
		text string
		idx  int
	}
	var cands []cand
	for i, f := range files {
		if f.Name == "" || strings.ContainsAny(f.Name, "[]()") {
			continue
		}
		// 原始路径更长优先,避免只链文件名尾巴。
		if f.Raw != "" && f.Raw != f.Name &&
			!strings.ContainsAny(f.Raw, "[]() ") {
			cands = append(cands, cand{f.Raw, i})
		}
		cands = append(cands, cand{f.Name, i})
	}
	if len(cands) == 0 {
		return text
	}
	// 长候选优先匹配。
	for i := 0; i < len(cands); i++ {
		for j := i + 1; j < len(cands); j++ {
			if len(cands[j].text) > len(cands[i].text) {
				cands[i], cands[j] = cands[j], cands[i]
			}
		}
	}
	var b strings.Builder
	i := 0
	for i < len(text) {
		ch := text[i]
		// 代码段原样跳过。
		if ch == '`' {
			j := strings.IndexByte(text[i+1:], '`')
			if j < 0 {
				b.WriteString(text[i:])
				break
			}
			b.WriteString(text[i : i+j+2])
			i += j + 2
			continue
		}
		// 已有 markdown 链接 [..](..) 原样跳过。
		if ch == '[' {
			if close := strings.Index(text[i:], "]("); close > 0 {
				if end := strings.IndexByte(text[i+close:], ')'); end > 0 {
					b.WriteString(text[i : i+close+end+1])
					i += close + end + 1
					continue
				}
			}
		}
		matched := false
		for _, cd := range cands {
			if !strings.HasPrefix(text[i:], cd.text) {
				continue
			}
			// ASCII 词边界:避免链到更长文件名的子串。
			if i > 0 && isASCIIWord(text[i-1]) {
				continue
			}
			after := i + len(cd.text)
			if after < len(text) && isASCIIWord(text[after]) {
				continue
			}
			b.WriteString("[" + cd.text + "](ada-file:" +
				strconv.Itoa(cd.idx) + ")")
			i = after
			matched = true
			break
		}
		if !matched {
			b.WriteByte(ch)
			i++
		}
	}
	return b.String()
}

func isASCIIWord(c byte) bool {
	return c == '_' || c == '-' || c == '.' ||
		(c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z')
}

// parseFileLink 解析 ada-file:N 内联链接目标。
func parseFileLink(dest string) (int, bool) {
	if !strings.HasPrefix(dest, "ada-file:") {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(dest, "ada-file:"))
	return n, err == nil && n >= 0
}

// conclusionProps 拼结论 markdown 的链接处理:ada-file 单击
// 打开、右键出文件菜单;普通链接不拦截(交回 markdown 默认
// 打开浏览器)。
func (u *UI) conclusionProps(c *hostui.Context, files []outputFileSnap) markdownProps {
	return markdownProps{
		Variant: markdownChat,
		OnLink: func(dest string) bool {
			if idx, ok := parseFileLink(dest); ok && idx < len(files) {
				u.openOutputFile(c, files[idx], false)
				return true
			}
			return false
		},
		LinkMenu: func(m *ui.Menu, dest string) {
			idx, ok := parseFileLink(dest)
			if !ok || idx >= len(files) {
				return
			}
			f := files[idx]
			for _, it := range fileMenuItems(f) {
				if it.Divider {
					m.Separator()
					continue
				}
				item := m.Item(it.Label).Disabled(it.Disabled)
				key := it.Key
				item.OnClick(func() {
					u.fileMenuAction(c, f, key)
					u.chatInv()
				})
			}
		},
	}
}

// textActionRetained 是清单行常显小动作(打开/定位/复制路径):
// 纯文字,禁用置灰不可点。
func textActionRetained(tk *ui.Signal[*theme.Tokens], label string,
	disabled bool, onClick func()) {
	el := rkit.FocusRing(ui.ButtonBase()).Label(label).Disabled(disabled)
	if !disabled {
		el.OnClick(onClick)
	}
	el.Style(
		s.MinHeight(28), s.PaddingX(spaceMD), s.Radius(6),
		s.NoShrink(true), s.Direction(s.Horizontal),
		s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if disabled {
				return s.TextColor(t.TextQuaternary)
			}
			return s.Of(s.TextColor(t.TextSecondary),
				s.Hover(s.Background(t.FillTertiary)))
		}),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(fontCaption), s.SingleLine(true))
	})
}

// outputFileRowRetained 画一枚产出文件清单行:扩展名徽标+
// 文件名(单击打开)+路径/大小/时间或已不存在说明+常显动作
// (打开/定位/复制路径);整行右键出文件菜单。结论下清单与
// 检查器产出页签共用同一行。
func outputFileRowRetained(u *UI, tk *ui.Signal[*theme.Tokens],
	hostCtx *hostui.Context, f outputFileSnap) {
	row := ui.Row().Style(
		s.Gap(spaceLG), s.Align(s.Center), s.Width(s.Fill),
		s.Padding(style.Pad(spaceSM, 0)),
	)
	u.attachFileMenu(row, hostCtx, f)
	row.Children(func() {
		badge := strings.ToUpper(f.Ext)
		if badge == "" {
			badge = "文件"
		}
		if len([]rune(badge)) > 4 {
			badge = string([]rune(badge)[:4])
		}
		ui.Box().Style(
			s.MinWidth(30), s.Height(30), s.PaddingX(4), s.Radius(6), s.NoShrink(true),
			s.Direction(s.Horizontal), s.Align(s.Center),
			s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(
					s.BorderWidth(style.Pad(1)),
					s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid),
					s.TextColor(t.TextTertiary))
			}),
		).Children(func() {
			ui.Text(badge).Style(s.FontSize(12), s.SingleLine(true))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceXS),
			s.Justify(s.Start)).Children(func() {
			nameEl := rkit.FocusRing(ui.ButtonBase()).Label("打开 " + f.Name).
				Disabled(!f.Exists)
			if f.Exists {
				nameEl.OnClick(func() {
					u.openOutputFile(hostCtx, f, false)
				})
			}
			nameEl.Style(
				s.Direction(s.Horizontal), s.Align(s.Center),
				s.Justify(s.Start), s.Width(s.Fill),
				s.Gap(spaceMD), s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					if f.Exists {
						return s.TextColor(t.PrimaryText)
					}
					return s.TextColor(t.TextTertiary)
				}),
			).Children(func() {
				ui.Text(f.Name).Style(s.FontSize(13),
					s.SingleLine(true), s.MinWidth(0))
				if !f.Exists {
					ui.Text("已不存在").Style(s.FontSize(fontCaption),
						s.SingleLine(true), s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextQuaternary
						}))
				}
			})
			sub := f.Display
			if f.Exists {
				parts := []string{f.Display}
				if !f.IsDir {
					parts = append(parts, fileSizeLabel(f.Size))
				}
				if label := fileModLabel(f.ModTime, time.Now()); label != "" {
					parts = append(parts, label)
				}
				sub = strings.Join(parts, " · ")
			} else {
				sub = "文件已被移动或删除 · 仅保留记录"
			}
			ui.Text(sub).Style(s.FontSize(fontCaption),
				s.SingleLine(true), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
		textActionRetained(tk, "打开", !f.Exists, func() {
			u.openOutputFile(hostCtx, f, false)
		})
		textActionRetained(tk, "定位", !f.Exists, func() {
			u.openOutputFile(hostCtx, f, true)
		})
		textActionRetained(tk, "复制路径", false, func() {
			u.fileMenuAction(hostCtx, f, "copy")
		})
	})
}

// outputListRetained 是结论下方产出文件清单:标题「产出文件
// · N」+逐行;超过 6 个默认收起其余,页内展开(深度≤1)。
func (br *transcriptBridge) outputListRetained(u *UI, msgID int, files []outputFileSnap) {
	if len(files) == 0 {
		return
	}
	tk := br.Tk
	open := u.reportOpen[fmt.Sprintf("%d:outputs", msgID)]
	shown := files
	if len(files) > 6 && !open {
		shown = files[:6]
	}
	ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		rkit.Divider(tk)
		ui.Text(fmt.Sprintf("产出文件 · %d", len(files))).Style(
			s.FontSize(fontCaption),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextTertiary
			}))
		for _, f := range shown {
			outputFileRowRetained(u, tk, br.hostCtx, f)
		}
		if len(files) > 6 {
			label := fmt.Sprintf("展开其余 %d 个", len(files)-6)
			if open {
				label = "收起"
			}
			textActionRetained(tk, label, false, func() {
				u.toggleReportOpen(msgID, "outputs")
				br.inv()
			})
		}
	})
}
