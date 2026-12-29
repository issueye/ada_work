// Package validationguide 是验证闭环说明 policy 插件(下沉批C):
// 原桌面宿主 validation_loop.go 的验证命令发现(扫描工作区根+
// 一层子目录标记文件)与【验证闭环】preamble 段迁到 agent 层,
// 机器人主轮(带任务契约 Brief)每步请求尾注入,文案与原
// preamble 逐字一致(去掉段自带前导换行)。
//
// 边界(判定权不下放):
//   - 本插件只发现命令、拼说明,不判 verified:验证结局与
//     契约条目完成判定仍在宿主(ada_chat validation_classify
//     严格口径),完成核对小结在 completion-audit;发现模板与
//     两侧分类同源对账(platform/validation Templates);
//   - 扫描经 seam/fs 虚拟路径(/workspace),不碰宿主路径:
//     符号链接指向工作区外由 fs 授权层拒绝(Stat/List denied),
//     本插件据此明示漏发现,不纳入外部项目命令;目录名净化
//     与命令模板走 platform/validation 共享口径,仓库内容
//     只能决定有没有这类项目,不能注入任意命令;
//   - 只在带 Brief 的会话注入(与原宿主 preamble 段同门):
//     AGENT/子代理/直连会话不注入,不扩大口径;发现结果按
//     (会话,轮)缓存一轮只扫一次,与原宿主每轮 preamble
//     扫描一次同频,尾段文本轮内稳定不废前缀缓存。
package validationguide

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/validation"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	seamfs "github.com/issueye/ada_go_v2/plugins/seam/fs"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// PolicyName 是插件 id。
const PolicyName = "validation-guide"

// llm/request 优先级见 seam/llm 登记表 PriorityValidationGuide。

// sourceLabel 是上报宿主过程行的来源标签。
const sourceLabel = "验证"

// rootListLimit 是根目录列举上限:宿主原 ReadDir 无上限,
// 这里给足余量,命中上限明示发现不完整不静默漏模块。
const rootListLimit = 50000

const maxTrackedTurns = 1024

type config struct {
	// Inject 是否注入验证闭环说明:nil(未配置)默认开启。
	Inject *bool `json:"inject,omitempty"`
}

func (c config) injectEnabled() bool { return c.Inject == nil || *c.Inject }

type turnKey struct{ sessionID, turnID string }

// guide 是插件状态:fs 服务 + 按轮缓存的说明文本。
type guide struct {
	chain    *seamfs.Chain
	onInject func(sessionID, turnID, text string)

	mu    sync.Mutex
	cache map[turnKey]string
	order []turnKey
}

func newGuide(chain *seamfs.Chain) *guide {
	return &guide{chain: chain, cache: map[turnKey]string{}}
}

// fsys 每请求现组装 fs 链:装配时底座 provider 可能未就绪,
// 且读标记应走装饰器链(caps/sandbox)同一授权面。
func (g *guide) fsys() (seamfs.FS, error) {
	if g.chain == nil {
		return nil, seamfs.Invalid("validation-guide: fs 服务未装配")
	}
	return g.chain.Get()
}

// errCodeIs 报告错误链上是否有指定 seam 错误码。
func errCodeIs(err error, code seamerr.Code) bool {
	var se *seamerr.Error
	return errors.As(err, &se) && se.Code == code
}

// textFor 返回本轮说明文本:同轮只扫一次;上报只在首次
// 扫描时发(宿主按轮+来源合并过程行,重复上报无意义)。
func (g *guide) textFor(ctx context.Context, sessionID, turnID string) string {
	key := turnKey{sessionID, turnID}
	g.mu.Lock()
	if text, ok := g.cache[key]; ok {
		g.mu.Unlock()
		return text
	}
	g.mu.Unlock()

	text := validation.GuideText(g.discover(ctx))

	g.mu.Lock()
	if _, ok := g.cache[key]; !ok {
		g.cache[key] = text
		g.order = append(g.order, key)
		for len(g.order) > maxTrackedTurns {
			delete(g.cache, g.order[0])
			g.order = g.order[1:]
		}
	}
	g.mu.Unlock()
	if g.onInject != nil {
		g.onInject(sessionID, turnID, text)
	}
	return text
}

// discover 扫描工作区根+一层子目录发现验证命令:跳过隐藏
// 目录与 node_modules/vendor/testdata;符号链接到工作区内
// 目录的子目录照扫,指向工作区外的不纳入并明示——说明会
// 要求模型运行发现到的命令,纳入外部链接等于要求在外部
// 项目里执行其 test/lint 脚本,越过用户指定的工作区边界;
// 无标记返回空,不编造命令。根在前、子目录按名排序。
func (g *guide) discover(ctx context.Context) validation.Discovery {
	fsys, err := g.fsys()
	if err != nil {
		// fs 底座未就绪:明示未发现,不静默当无命令。
		return validation.Discovery{Notes: []string{validation.NoteRootUnreadable}}
	}
	var disc validation.Discovery
	cmds, notes := g.discoverIn(ctx, fsys, "")
	disc.Commands = append(disc.Commands, cmds...)
	disc.Notes = append(disc.Notes, notes...)

	entries, err := fsys.List(ctx, seamfs.ListRequest{Path: "/workspace", Limit: rootListLimit})
	if err != nil {
		// 根目录不可读:子模块全漏扫必须明示,不静默当无模块。
		disc.Notes = append(disc.Notes, validation.NoteRootUnreadable)
		return disc
	}
	if len(entries) >= rootListLimit {
		disc.Notes = append(disc.Notes, validation.NoteRootTruncated)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })

	scanned, truncated, unsafe, unresolved, hiddenModules := 0, 0, 0, 0, 0
	var external []string
	for _, e := range entries {
		name := e.Name
		if strings.HasPrefix(name, ".") {
			// 隐藏目录照例不扫,但带项目标记的隐藏模块漏发现
			// 要明示(.git 除外,它不是模块);无标记的隐藏
			// 目录(.github/.vscode)不刷噪声。
			if name != ".git" && (e.Kind == seamfs.KindDir || e.Kind == seamfs.KindSymlink) &&
				g.hasAnyMarker(ctx, fsys, name) {
				hiddenModules++
			}
			continue
		}
		if name == "node_modules" || name == "vendor" || name == "testdata" {
			continue
		}
		isDir, isExternal, isUnresolved := g.classifyEntry(ctx, fsys, e)
		if !isDir {
			continue
		}
		if !validation.SafeDirName(name) {
			// 危险目录名不发现命令:它进说明与 cd 命令都是
			// 注入面,漏发现明示也比发可注入命令安全。
			unsafe++
			continue
		}
		if isExternal {
			external = append(external, name)
			continue
		}
		if isUnresolved {
			unresolved++
			continue
		}
		if scanned >= validation.ScanSubdirCap {
			truncated++
			continue
		}
		scanned++
		cmds, notes := g.discoverIn(ctx, fsys, name)
		disc.Commands = append(disc.Commands, cmds...)
		disc.Notes = append(disc.Notes, notes...)
	}
	if truncated > 0 {
		disc.Notes = append(disc.Notes, validation.NoteTruncated(truncated))
	}
	if unsafe > 0 {
		disc.Notes = append(disc.Notes, validation.NoteUnsafeDir(unsafe))
	}
	if len(external) > 0 {
		disc.Notes = append(disc.Notes, validation.NoteExternalLinks(external))
	}
	if unresolved > 0 {
		disc.Notes = append(disc.Notes, validation.NoteUnresolvedLinks(unresolved))
	}
	if hiddenModules > 0 {
		disc.Notes = append(disc.Notes, validation.NoteHiddenModules(hiddenModules))
	}
	return disc
}

// classifyEntry 判定根条目是不是子目录:普通目录直接是;
// 符号链接 Stat 跟随——目标目录照扫,授权拒绝(指向根外)
// 记 external,断链静默跳过(与原宿主 Stat 失败同口径),
// 其它错误记 unresolved 明示。
func (g *guide) classifyEntry(ctx context.Context, fsys seamfs.FS, e seamfs.DirEntry) (isDir, external, unresolved bool) {
	switch e.Kind {
	case seamfs.KindDir:
		return true, false, false
	case seamfs.KindSymlink:
		info, err := fsys.Stat(ctx, e.Path)
		if err != nil {
			if errCodeIs(err, seamfs.CodeDenied) {
				// 指向工作区外:先按目录候选走目录名净化,
				// 再明示外部链接(与原宿主判定顺序一致)。
				return true, true, false
			}
			if errCodeIs(err, seamfs.CodeNotFound) {
				return false, false, false
			}
			return true, false, true
		}
		return info.Kind == seamfs.KindDir, false, false
	}
	return false, false, false
}

// hasAnyMarker 报告隐藏子目录里有没有任一项目标记文件。
func (g *guide) hasAnyMarker(ctx context.Context, fsys seamfs.FS, rel string) bool {
	entries, err := fsys.List(ctx, seamfs.ListRequest{Path: seamfs.Path("/workspace/" + rel), Limit: rootListLimit})
	if err != nil {
		return false
	}
	for _, e := range entries {
		for _, marker := range validation.MarkerNames {
			if e.Name == marker && e.Kind != seamfs.KindDir {
				return true
			}
		}
	}
	return false
}

// discoverIn 发现单个目录(根或一层子目录)内的验证命令;
// rel 是相对工作区根的目录(根为空串),进 Dir 与 Why。
// 标记文件存在但不可读/过大时返回说明,不静默当无命令。
func (g *guide) discoverIn(ctx context.Context, fsys seamfs.FS, rel string) ([]validation.Command, []string) {
	why := func(marker string) string {
		if rel == "" {
			return marker
		}
		return rel + "/" + marker
	}
	dirPath := seamfs.Path("/workspace")
	if rel != "" {
		dirPath = seamfs.Path("/workspace/" + rel)
	}
	entries, err := fsys.List(ctx, seamfs.ListRequest{Path: dirPath, Limit: rootListLimit})
	if err != nil {
		if rel == "" {
			// 根不可读由 discover 统一明示,这里不重复。
			return nil, nil
		}
		return nil, []string{rel + " 目录不可读,未发现对应验证命令,改动该模块时自行确认"}
	}
	byName := map[string]seamfs.DirEntry{}
	for _, e := range entries {
		byName[e.Name] = e
	}
	var out []validation.Command
	var notes []string
	// has 报告标记是可读普通文件:存在却不是(目录/FIFO/
	// 断链/指向根外/不可读)明示,不静默当无标记。
	has := func(name string) bool {
		e, ok := byName[name]
		if !ok {
			return false
		}
		if e.Kind == seamfs.KindDir || e.Kind == seamfs.KindOther {
			notes = append(notes, why(name)+
				" 存在但不是可读的普通文件,未发现对应验证命令,改动该模块时自行确认")
			return false
		}
		if e.Kind == seamfs.KindSymlink {
			info, serr := fsys.Stat(ctx, e.Path)
			if serr != nil || info.Kind == seamfs.KindDir || info.Kind == seamfs.KindOther {
				notes = append(notes, why(name)+
					" 存在但不是可读的普通文件,未发现对应验证命令,改动该模块时自行确认")
				return false
			}
		}
		return true
	}
	readMarker := func(name string, maxBytes int64) ([]byte, bool) {
		e := byName[name]
		if info, serr := fsys.Stat(ctx, e.Path); serr == nil && info.Size > maxBytes {
			return nil, false
		}
		res, rerr := fsys.Read(ctx, seamfs.ReadRequest{
			Path: e.Path, Limit: maxBytes, Format: seamfs.FormatText,
		})
		if rerr != nil || res.Truncated || res.Size > maxBytes {
			return nil, false
		}
		return []byte(res.Content), true
	}
	if has("go.mod") {
		out = append(out,
			validation.Command{Command: "go vet ./...", Why: why("go.mod"), Dir: rel},
			validation.Command{Command: "go test ./...", Why: why("go.mod"), Dir: rel})
	}
	if has("package.json") {
		raw, ok := readMarker("package.json", validation.PackageJSONMaxBytes)
		scripts, parsed := validation.ParsePackageScripts(raw)
		if !ok || !parsed {
			notes = append(notes, why("package.json")+
				" 存在但过大/不可读/解析失败,未发现 npm 验证命令,改动该模块时自行确认")
		} else {
			for _, name := range []string{"typecheck", "lint", "test"} {
				if strings.TrimSpace(scripts[name]) != "" {
					out = append(out, validation.Command{
						Command: "npm run " + name,
						Why:     why("package.json scripts." + name), Dir: rel,
					})
				}
			}
		}
	}
	if has("Cargo.toml") {
		out = append(out, validation.Command{Command: "cargo test", Why: why("Cargo.toml"), Dir: rel})
	}
	if has("pyproject.toml") || has("pytest.ini") || has("setup.py") {
		out = append(out, validation.Command{Command: "python -m pytest -q", Why: why("Python 项目标记"), Dir: rel})
	}
	if has("Makefile") {
		raw, ok := readMarker("Makefile", validation.MakefileMaxBytes)
		if !ok {
			notes = append(notes, why("Makefile")+
				" 存在但过大/不可读,未确认 test 目标,改动该模块时自行确认")
		} else if validation.MakefileHasTest(raw) {
			out = append(out, validation.Command{Command: "make test", Why: why("Makefile test 目标"), Dir: rel})
		}
	}
	return out, notes
}

// Plugin 返回 validation-guide 插件:llm/request 尾注入
// 验证闭环说明,不停轮、不拒绝工具、不判 verified。
func Plugin() contract.Plugin {
	return contract.Func(PolicyName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		var raw config
		if err := cfg.Decode(&raw); err != nil {
			return nil, contract.Fail(contract.CodeInvalid, "validation-guide: 解析配置失败: %v", err)
		}
		if !raw.injectEnabled() {
			return nil, nil
		}
		// fs 是可选依赖:最小 preset(如 examples/rpc 回放线)
		// 没有 seam-fs 时插件照常装配,发现明示根不可读,
		// 不让整组不可装配;有 fs 时走装饰器链授权面。
		var chain *seamfs.Chain
		if v, ok := ctx.TryService("fs"); ok {
			chain, _ = v.(*seamfs.Chain)
		}
		g := newGuide(chain)
		g.onInject = func(sessionID, turnID, text string) {
			data, merr := json.Marshal(control.ContextInjected{Source: sourceLabel, Text: text})
			if merr != nil {
				return
			}
			// 上报只影响宿主过程行,脱离回合取消上下文防展示事件被丢。
			ctx.EmitContext(context.Background(), control.EventUpdate, control.Update{
				SessionID: sessionID, TurnID: turnID, Kind: control.UpdateContext, Data: data,
			})
		}
		ctx.OnWaterfall(llm.EventRequest, func(reqCtx context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
			req, ok := input.(*llm.Request)
			if !ok || req == nil || req.SessionID == "" {
				return next(input)
			}
			// 只认带契约的会话(机器人主轮,与原宿主 preamble
			// 段同门);会话未知/无契约不注入、不猜模式。
			sess, ok := session.FromContext(reqCtx)
			if !ok || sess == nil || sess.ID() != req.SessionID || sess.Meta().Brief == nil {
				return next(input)
			}
			text := g.textFor(reqCtx, req.SessionID, req.TurnID)
			// post-next 追加:下游召回等按用户原话处理完再挂验证段。
			out, err := next(input)
			if err != nil || strings.TrimSpace(text) == "" {
				return out, err
			}
			target := req
			if got, ok := out.(*llm.Request); ok && got != nil {
				target = got
			}
			target.Messages = append(target.Messages, llm.Message{
				Role:    llm.RoleUser,
				Content: []llm.Block{{Kind: llm.BlockText, Text: text}},
			})
			return out, nil
		}, contract.WithPriority(llm.PriorityValidationGuide))
		return nil, nil
	}).WithOptional("fs")
}
