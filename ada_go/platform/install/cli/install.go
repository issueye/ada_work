// Package cli 是 install 域命令的实现：verify / install / upgrade / uninstall /
// list / rollback / repo / update。
//
// 它们和 host/cli 的装配类命令（plan/up/agent/rpc/inspect/check/serve）理由不同，
// 因此分开：装配命令要读 preset、起 kernel；install 命令只面对插件目录与安装根，
// 不碰 kernel。分开之后 host/cli 不再随「安装/签名/仓库」一起变厚
// （AGENTS §5.3 的 host 预算；ADR 0022 §3 方案 A 记的就是这笔拆分欠账）。
//
// 本包属于 platform/install 一层，仍然只做命令映射：参数解析、中文输出、退出码。
// 参数解析与退出码走 platform/cli 的统一口径，这里只写「每条命令的开关表」与
// 「解析完之后做什么」；安装策略、摘要、签名的实现都在 platform/install。
package cli

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/issueye/ada_go_v2/platform/cli"
	"github.com/issueye/ada_go_v2/platform/install"
	"github.com/issueye/ada_plugin"
)

// 开关表。命令行上能出现的每一种写法都只在这里声明一次；
// 命令实现不再自己遍历 args、也不自己判断 "-" 前缀。
var (
	flagKeys     = cli.Flag{Name: "-keys", HasValue: true}
	flagDest     = cli.Flag{Name: "-dest", HasValue: true}
	flagRequire  = cli.Flag{Name: "-require-signature"}
	flagRequireR = cli.Flag{Name: "-require-repo-signature"}
	flagYes      = cli.Flag{Name: "-yes"}
	flagKeep     = cli.Flag{Name: "-keep"}
	flagJSON     = cli.Flag{Name: "-json"}

	// parserVerify 对应 verify / install / upgrade：一个目录 + 密钥 + 签名开关。
	parserVerify = cli.New(flagKeys, flagRequire, flagYes, flagKeep, flagDest)
	// parserDest 对应 list / uninstall / rollback：安装根，位置参数至多一个 id。
	parserDest = cli.New(flagDest)
	// parserRepo 对应 repo：一个 URL + 仓库验签开关 + json。
	parserRepo = cli.New(flagKeys, flagRequireR, flagJSON)
	// parserUpdate 对应 update：id + 仓库来源 + 安装根 + 两组验签开关。
	parserUpdate = cli.New(flagKeys, flagRequire, flagRequireR, flagYes, flagDest, flagJSON,
		cli.Flag{Name: "-repo", HasValue: true}, cli.Flag{Name: "-repo-url", HasValue: true})
)

// Runner 执行 install 家族命令。
//
// Usage 交给调用方（host/cli）注入：参数错误时打出的仍是同一条总用法表，
// 本包不复制用法文本，避免两处漂移。
type Runner struct {
	Usage func(io.Writer)
}

// New 创建一个 Runner；usage 为 nil 时参数错误只打错误本身。
func New(usage func(io.Writer)) Runner { return Runner{Usage: usage} }

// run 统一走 platform/cli.Runner：参数错 → 2 + 用法，运行失败 → 1，成功 → 0。
func (r Runner) run(args []string, out, errOut io.Writer, maxPos int, p *cli.Parser,
	fn func(cli.Params, io.Writer, io.Writer) error) int {
	return cli.Runner{Usage: r.Usage}.Run(args, out, errOut, maxPos, p, fn)
}

// requireDir 取位置参数里的插件目录。缺了就是用法错误。
func requireDir(p cli.Params) (string, error) {
	if len(p.Positional) == 0 || p.Positional[0] == "" {
		return "", cli.Usagef("需要给出插件目录")
	}
	return p.Positional[0], nil
}

// requireIDAndDest 取「插件 id + -dest」，缺任一项都报同一句。
//
// 两者一起报而不是分开报：用户少给一个时，另一句「需要插件 id」会把他引去
// 补错的地方，而实际命令两条都缺。文案与拆分前逐字一致。
func requireIDAndDest(p cli.Params) (string, string, error) {
	id := ""
	if len(p.Positional) > 0 {
		id = p.Positional[0]
	}
	dest := p.String("-dest")
	if id == "" || dest == "" {
		return "", "", cli.Usagef("需要插件 id 与 -dest 安装根目录")
	}
	return id, dest, nil
}

// requireDest 取 -dest 安装根。
func requireDest(p cli.Params) (string, error) {
	dest := p.String("-dest")
	if dest == "" {
		return "", cli.Usagef("缺少 -dest 安装根目录")
	}
	return dest, nil
}

// Verify 校验插件目录的清单/摘要/签名。
func (r Runner) Verify(args []string, out, errOut io.Writer) int {
	return r.run(args, out, errOut, 1, parserVerify, func(p cli.Params, w, ew io.Writer) error {
		dir, err := requireDir(p)
		if err != nil {
			return err
		}
		keys, err := loadKeyRing(p.String("-keys"))
		if err != nil {
			return fmt.Errorf("加载密钥失败: %w", err)
		}
		info, err := install.VerifyDir(dir, install.Options{Keys: keys, RequireSignature: p.Has("-require-signature")})
		if err != nil {
			return fmt.Errorf("校验失败: %w", err)
		}
		fmt.Fprintf(w, "插件: %s@%s(%s)\n摘要: %s\n信任: %s\n已签名: %v\n%s",
			info.ID, info.Version, info.Kind, info.Digest, info.Trust, info.Signed, permissionLines(info))
		return nil
	})
}

// Uninstall 从安装根移除一个插件。
func (r Runner) Uninstall(args []string, out, errOut io.Writer) int {
	return r.run(args, out, errOut, 1, parserDest, func(p cli.Params, w, ew io.Writer) error {
		id, dest, err := requireIDAndDest(p)
		if err != nil {
			return err
		}
		removed, err := install.Uninstall(dest, id)
		if err != nil {
			return fmt.Errorf("卸载失败: %w", err)
		}
		fmt.Fprintf(w, "已卸载: %s(删除 %d 个版本)\n", id, removed)
		return nil
	})
}

// permissions 是安装同意要覆盖的全部权限面:五类声明缺一不可——
// caps(seam 调用授权)、host(TS 宿主命名空间白名单)、
// hostMethods(ada:host.invoke 可调的宿主反向方法)、
// ui.capabilities(桌面宿主服务白名单)、assets(将从外部域名下载
// 大文件落盘)、command 指令贡献(在输入区面板新增可点入口,批 2)。
// 只看 caps 会让 host:["shell","secrets"] 的插件
// 绕过同意直接安装;assets 同理——下载来源与大小必须先经同意。
type permissions struct {
	caps        []string
	host        []string
	hostMethods []string
	ui          []string
	assets      []ada_plugin.Asset
	commands    []string
	waterfalls  []string
	emits       []string
	// uiRuntime 是 UI 运行时标识(批2):带 ui 段即声明,同名能力
	// 在新运行时下权力不同,安装同意须覆盖它。
	uiRuntime string
}

func permissionsOf(info *install.Info) permissions {
	if info == nil || info.Manifest == nil {
		return permissions{}
	}
	m := info.Manifest
	p := permissions{caps: m.Caps, host: m.Host, hostMethods: m.HostMethods,
		ui: m.UICapabilities(), assets: m.Assets}
	if m.Events != nil {
		p.waterfalls = m.Events.Waterfall
		p.emits = m.Events.Emit
	}
	if m.UI != nil {
		p.uiRuntime = ada_plugin.UIRuntimeSurface
	}
	for _, slot := range m.UISlots() {
		if slot.Slot != "command" {
			continue
		}
		entry := slot.Component
		if title := strings.TrimSpace(slot.Title); title != "" {
			entry += ":" + title
		}
		p.commands = append(p.commands, entry)
	}
	return p
}

// any 报告是否声明了任一权限;六类全空才可免同意直接安装。
func (p permissions) any() bool {
	return len(p.caps) > 0 || len(p.host) > 0 || len(p.hostMethods) > 0 ||
		len(p.ui) > 0 || len(p.assets) > 0 || len(p.commands) > 0 || p.uiRuntime != "" ||
		len(p.waterfalls) > 0 || len(p.emits) > 0
}

// permissionLines 把全部权限逐类展示(空类写「(无)」,不藏匿);
// assets 逐项展示名称、大小与来源域名——同意的对象是这三件事。
func permissionLines(info *install.Info) string {
	p := permissionsOf(info)
	line := func(label string, items []string) string {
		if len(items) == 0 {
			return label + ": (无)\n"
		}
		return label + ": " + strings.Join(items, ", ") + "\n"
	}
	out := line("能力", p.caps) + line("宿主命名空间", p.host) +
		line("宿主反向方法", p.hostMethods) + line("界面能力", p.ui) +
		line("输入区指令", p.commands) +
		line("事件改写(waterfall)", p.waterfalls) + line("事件广播(emit)", p.emits)
	if p.uiRuntime != "" {
		out += "界面运行时: " + p.uiRuntime + "\n"
	} else {
		out += "界面运行时: (无)\n"
	}
	if len(p.assets) == 0 {
		return out + "资产下载: (无)\n"
	}
	out += "资产下载:\n"
	for _, a := range p.assets {
		host := a.URL
		if u, err := url.Parse(a.URL); err == nil && u.Host != "" {
			host = u.Host
		}
		out += fmt.Sprintf("  %s: %d 字节,来源 %s\n", a.Name, a.Size, host)
	}
	return out
}

// consent 是安装/升级共用的同意检查:声明任一权限(caps/host/
// hostMethods/ui.capabilities/assets/command/waterfall/emit)的插件都需要 -yes;拒绝即不安装(调用方在
// consent 报错时不会走到落盘)。无 caps 但有 host/ui/assets 同样拦截。
func consent(info *install.Info, yes bool, out, errOut io.Writer) error {
	if !permissionsOf(info).any() || yes {
		return nil
	}
	fmt.Fprintf(out, "插件: %s@%s(信任 %s,已签名 %v)\n%s",
		info.ID, info.Version, info.Trust, info.Signed, permissionLines(info))
	// 缺 -yes 是用法问题（用户没给出确认），不是运行失败。
	return cli.Usagef("该插件声明了权限,需要 -yes 确认")
}

// Upgrade 升级安装根里已有的插件。
func (r Runner) Upgrade(args []string, out, errOut io.Writer) int {
	return r.run(args, out, errOut, 1, parserVerify, func(p cli.Params, w, ew io.Writer) error {
		dir, err := requireDir(p)
		if err != nil {
			return err
		}
		dest, err := requireDest(p)
		if err != nil {
			return err
		}
		keys, err := loadKeyRing(p.String("-keys"))
		if err != nil {
			return fmt.Errorf("加载密钥失败: %w", err)
		}
		opts := install.Options{Keys: keys, RequireSignature: p.Has("-require-signature")}
		preview, err := install.VerifyDir(dir, opts)
		if err != nil {
			return fmt.Errorf("校验失败: %w", err)
		}
		if err := consent(preview, p.Has("-yes"), w, ew); err != nil {
			return err
		}
		opts.KeepPrevious = p.Has("-keep")
		info, err := install.Upgrade(dir, dest, opts)
		if err != nil {
			return fmt.Errorf("升级失败: %w", err)
		}
		fmt.Fprintf(w, "已升级: %s@%s → %s\n", info.ID, info.Version, info.Dir)
		return nil
	})
}

// Repo 读取仓库索引(可选验签),列出可用版本。
func (r Runner) Repo(args []string, out, errOut io.Writer) int {
	return r.run(args, out, errOut, 1, parserRepo, func(p cli.Params, w, ew io.Writer) error {
		url, err := requireDir(p)
		if err != nil {
			// 这里的位置参数是 URL，不是插件目录；错误文案要贴合实际。
			return cli.Usagef("需要仓库索引 URL")
		}
		keys, err := loadKeyRing(p.String("-keys"))
		if err != nil {
			return fmt.Errorf("加载密钥失败: %w", err)
		}
		entries, err := install.FetchRepoIndex(context.Background(), url, keys, p.Has("-require-repo-signature"))
		if err != nil {
			return fmt.Errorf("读取仓库失败: %w", err)
		}
		if p.Has("-json") {
			b, err := json.MarshalIndent(map[string]any{"ok": true, "entries": entries}, "", "  ")
			if err != nil {
				return fmt.Errorf("序列化失败: %w", err)
			}
			fmt.Fprintln(w, string(b))
			return nil
		}
		if len(entries) == 0 {
			fmt.Fprintln(w, "仓库: (空)")
			return nil
		}
		fmt.Fprintf(w, "仓库插件(%d):\n", len(entries))
		for _, e := range entries {
			fmt.Fprintf(w, "  %s@%s dir=%s\n", e.ID, e.Version, e.Dir)
		}
		return nil
	})
}

// Update 从本地仓库目录或在线仓库更新一个插件。
func (r Runner) Update(args []string, out, errOut io.Writer) int {
	return r.run(args, out, errOut, 1, parserUpdate, func(p cli.Params, w, ew io.Writer) error {
		// 三个条件一起判、一起报：少给一项时逐条报会把人引去补错的地方。
		id := ""
		if len(p.Positional) > 0 {
			id = p.Positional[0]
		}
		repo, repoURL := p.String("-repo"), p.String("-repo-url")
		dest := p.String("-dest")
		if id == "" || dest == "" || (repo == "") == (repoURL == "") {
			return cli.Usagef("需要插件 id、且 -repo 与 -repo-url 二选一、-dest 安装根")
		}
		keys, err := loadKeyRing(p.String("-keys"))
		if err != nil {
			return fmt.Errorf("加载密钥失败: %w", err)
		}
		opts := install.Options{
			Keys: keys, RequireSignature: p.Has("-require-signature"),
			RepoKeys: keys, RequireRepoSignature: p.Has("-require-repo-signature"),
		}
		if repoURL != "" {
			preview, err := install.PreviewRemoteUpdate(context.Background(), repoURL, id, opts)
			if err != nil {
				return fmt.Errorf("校验在线版本失败: %w", err)
			}
			if err := consent(preview, p.Has("-yes"), w, ew); err != nil {
				return err
			}
			info, err := install.UpdateFromRemote(context.Background(), repoURL, id, dest, opts)
			if err != nil {
				return fmt.Errorf("更新失败: %w", err)
			}
			fmt.Fprintf(w, "已更新: %s@%s → %s\n", info.ID, info.Version, info.Dir)
			return nil
		}
		preview, err := install.PreviewRepoUpdate(repo, id, opts)
		if err != nil {
			return fmt.Errorf("校验仓库版本失败: %w", err)
		}
		if err := consent(preview, p.Has("-yes"), w, ew); err != nil {
			return err
		}
		info, err := install.UpdateFromRepo(repo, id, dest, opts)
		if err != nil {
			return fmt.Errorf("更新失败: %w", err)
		}
		fmt.Fprintf(w, "已更新: %s@%s → %s\n", info.ID, info.Version, info.Dir)
		return nil
	})
}

// Rollback 回滚到上一个版本。
func (r Runner) Rollback(args []string, out, errOut io.Writer) int {
	return r.run(args, out, errOut, 1, parserDest, func(p cli.Params, w, ew io.Writer) error {
		id, dest, err := requireIDAndDest(p)
		if err != nil {
			return err
		}
		version, err := install.Rollback(dest, id)
		if err != nil {
			return fmt.Errorf("回滚失败: %w", err)
		}
		fmt.Fprintf(w, "已回滚: %s → %s\n", id, version)
		return nil
	})
}

// List 列出安装根目录的索引。
func (r Runner) List(args []string, out, errOut io.Writer) int {
	return r.run(args, out, errOut, 0, parserDest, func(p cli.Params, w, ew io.Writer) error {
		dest, err := requireDest(p)
		if err != nil {
			return err
		}
		entries, err := install.List(dest)
		if err != nil {
			return fmt.Errorf("读取索引失败: %w", err)
		}
		if len(entries) == 0 {
			fmt.Fprintln(w, "已安装插件: (空)")
			return nil
		}
		fmt.Fprintf(w, "已安装插件(%d):\n", len(entries))
		for _, e := range entries {
			capsList := strings.Join(e.Caps, ", ")
			if capsList == "" {
				capsList = "(无)"
			}
			fmt.Fprintf(w, "  %s@%s trust=%s signed=%v caps=%s\n", e.ID, e.Version, e.Trust, e.Signed, capsList)
		}
		return nil
	})
}

// Install 校验后原子安装一个插件目录。
func (r Runner) Install(args []string, out, errOut io.Writer) int {
	return r.run(args, out, errOut, 1, parserVerify, func(p cli.Params, w, ew io.Writer) error {
		dir, err := requireDir(p)
		if err != nil {
			return err
		}
		dest, err := requireDest(p)
		if err != nil {
			return err
		}
		if p.Has("-keep") {
			// -keep 只对 upgrade 有意义：写错命令时明确报错，而不是静默忽略。
			return cli.Usagef("-keep 只用于 upgrade")
		}
		keys, err := loadKeyRing(p.String("-keys"))
		if err != nil {
			return fmt.Errorf("加载密钥失败: %w", err)
		}
		opts := install.Options{Keys: keys, RequireSignature: p.Has("-require-signature")}
		preview, err := install.VerifyDir(dir, opts)
		if err != nil {
			return fmt.Errorf("校验失败: %w", err)
		}
		if err := consent(preview, p.Has("-yes"), w, ew); err != nil {
			return err
		}
		info, err := install.Install(dir, dest, opts)
		if err != nil {
			return fmt.Errorf("安装失败: %w", err)
		}
		fmt.Fprintf(w, "已安装: %s@%s → %s(信任 %s,已签名 %v)\n", info.ID, info.Version, info.Dir, info.Trust, info.Signed)
		return nil
	})
}

// keyFileEntry 是密钥文件里的一项。
type keyFileEntry struct {
	Public string `json:"public"`
	Trust  string `json:"trust"`
}

// loadKeyRing 读取密钥文件；路径为空时返回 nil（不要求验签）。
func loadKeyRing(path string) (map[string]install.Key, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw map[string]keyFileEntry
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	out := make(map[string]install.Key, len(raw))
	for id, entry := range raw {
		pub, err := base64.StdEncoding.DecodeString(entry.Public)
		if err != nil {
			return nil, fmt.Errorf("密钥 %q 不是合法 base64: %w", id, err)
		}
		// 信任等级的合法性由 install 层判定：非法等级必须报错，不能静默降级。
		trust, err := install.TrustFromKey(entry.Trust)
		if err != nil {
			return nil, err
		}
		out[id] = install.Key{Public: ed25519.PublicKey(pub), Trust: trust}
	}
	return out, nil
}
