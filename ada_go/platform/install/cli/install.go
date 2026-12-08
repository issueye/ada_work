// Package cli 是 install 域命令的实现：verify / install / upgrade / uninstall /
// list / rollback / repo / update。
//
// 它们和 host/cli 的装配类命令（plan/up/agent/acp/inspect/check/serve）理由不同，
// 因此分开：装配命令要读 preset、起 kernel；install 命令只面对插件目录与安装根，
// 不碰 kernel。分开之后 host/cli 不再随「安装/签名/仓库」一起变厚
// （AGENTS §5.3 的 host 预算；ADR 0022 §3 方案 A 记的就是这笔拆分欠账）。
//
// 本包属于 platform/install 一层，仍然只做命令映射：参数解析 + 中文输出 + 退出码；
// 安装策略、摘要、签名的实现都在 platform/install，不在这里。
package cli

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/issueye/ada_go_v2/platform/install"
)

// Runner 执行 install 家族命令。它只持有一个 printUsage 回调：
// 参数错误时把总用法打给用户，而不必让本包认识 host/cli 的其余命令。
//
// 用法表的正文留在 host/cli（那是用户看到的唯一一份）；本包只在出错时回调它。
type Runner struct {
	printUsage func(io.Writer)
}

// New 创建一个 Runner；printUsage 为 nil 时参数错误只打错误本身。
func New(printUsage func(io.Writer)) Runner {
	if printUsage == nil {
		printUsage = func(io.Writer) {}
	}
	return Runner{printUsage: printUsage}
}

type keyFileEntry struct {
	Public string `json:"public"`
	Trust  string `json:"trust"`
}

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
		trust, err := install.TrustFromKey(entry.Trust)
		if err != nil {
			return nil, err
		}
		out[id] = install.Key{Public: ed25519.PublicKey(pub), Trust: trust}
	}
	return out, nil
}

func parseVerifyArgs(args []string) (dir, keys string, require bool, bad string) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-keys":
			if i+1 >= len(args) {
				return "", "", false, "-keys 缺少文件参数"
			}
			keys = args[i+1]
			i++
		case a == "-require-signature":
			require = true
		case strings.HasPrefix(a, "-"):
			return "", "", false, "未知参数 " + a
		default:
			if dir != "" {
				return "", "", false, "多余的参数 " + a
			}
			dir = a
		}
	}
	if dir == "" {
		return "", "", false, "需要给出插件目录"
	}
	return dir, keys, require, ""
}

func (r Runner) Verify(args []string, out, errOut io.Writer) int {
	dir, keysPath, require, bad := parseVerifyArgs(args)
	if bad != "" {
		fmt.Fprintln(errOut, bad)
		r.printUsage(errOut)
		return 2
	}
	keys, err := loadKeyRing(keysPath)
	if err != nil {
		fmt.Fprintln(errOut, "加载密钥失败:", err)
		return 1
	}
	info, err := install.VerifyDir(dir, install.Options{Keys: keys, RequireSignature: require})
	if err != nil {
		fmt.Fprintln(errOut, "校验失败:", err)
		return 1
	}
	capList := strings.Join(info.Manifest.Caps, ", ")
	if capList == "" {
		capList = "(无)"
	}
	fmt.Fprintf(out, "插件: %s@%s(%s)\n摘要: %s\n信任: %s\n已签名: %v\n能力: %s\n",
		info.ID, info.Version, info.Kind, info.Digest, info.Trust, info.Signed, capList)
	return 0
}

// parseInstallArgs 解析 install 参数;-dest 是 install 专属,不能走 verify 的参数解析。
func (r Runner) Uninstall(args []string, out, errOut io.Writer) int {
	id := ""
	dest := ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-dest":
			if i+1 >= len(args) {
				fmt.Fprintln(errOut, "-dest 缺少目录参数")
				r.printUsage(errOut)
				return 2
			}
			dest = args[i+1]
			i++
		case strings.HasPrefix(a, "-"):
			fmt.Fprintln(errOut, "未知参数 "+a)
			r.printUsage(errOut)
			return 2
		default:
			if id != "" {
				fmt.Fprintln(errOut, "多余的参数 "+a)
				r.printUsage(errOut)
				return 2
			}
			id = a
		}
	}
	if id == "" || dest == "" {
		fmt.Fprintln(errOut, "需要插件 id 与 -dest 安装根目录")
		r.printUsage(errOut)
		return 2
	}
	removed, err := install.Uninstall(dest, id)
	if err != nil {
		fmt.Fprintln(errOut, "卸载失败:", err)
		return 1
	}
	fmt.Fprintf(out, "已卸载: %s(删除 %d 个版本)\n", id, removed)
	return 0
}

// consent 是安装/升级共用的同意检查:声明能力的插件需要 -yes。
func consent(info *install.Info, yes bool, out, errOut io.Writer) bool {
	if len(info.Manifest.Caps) == 0 || yes {
		return true
	}
	fmt.Fprintf(out, "插件: %s@%s(信任 %s,已签名 %v)\n能力: %s\n",
		info.ID, info.Version, info.Trust, info.Signed, strings.Join(info.Manifest.Caps, ", "))
	fmt.Fprintln(errOut, "该插件声明了能力,需要 -yes 确认")
	return false
}

func (r Runner) Upgrade(args []string, out, errOut io.Writer) int {
	dir, dest, keysPath, require, yes, keep, bad := parseInstallArgs(args)
	if bad != "" {
		fmt.Fprintln(errOut, bad)
		r.printUsage(errOut)
		return 2
	}
	keys, err := loadKeyRing(keysPath)
	if err != nil {
		fmt.Fprintln(errOut, "加载密钥失败:", err)
		return 1
	}
	preview, err := install.VerifyDir(dir, install.Options{Keys: keys, RequireSignature: require})
	if err != nil {
		fmt.Fprintln(errOut, "校验失败:", err)
		return 1
	}
	if !consent(preview, yes, out, errOut) {
		return 2
	}
	info, err := install.Upgrade(dir, dest, install.Options{Keys: keys, RequireSignature: require, KeepPrevious: keep})
	if err != nil {
		fmt.Fprintln(errOut, "升级失败:", err)
		return 1
	}
	fmt.Fprintf(out, "已升级: %s@%s → %s\n", info.ID, info.Version, info.Dir)
	return 0
}

// cmdRepo 在线读取仓库索引(可选验签),列出可用版本。
func (r Runner) Repo(args []string, out, errOut io.Writer) int {
	url := ""
	keysPath := ""
	requireRepo := false
	asJSON := false
	bad := ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-keys":
			if i+1 >= len(args) {
				bad = "-keys 缺少文件参数"
				break
			}
			keysPath = args[i+1]
			i++
		case a == "-require-repo-signature":
			requireRepo = true
		case a == "-json":
			asJSON = true
		case strings.HasPrefix(a, "-"):
			bad = "未知参数 " + a
		default:
			if url != "" {
				bad = "多余的参数 " + a
			} else {
				url = a
			}
		}
		if bad != "" {
			break
		}
	}
	if bad != "" {
		fmt.Fprintln(errOut, bad)
		r.printUsage(errOut)
		return 2
	}
	if url == "" {
		fmt.Fprintln(errOut, "需要仓库索引 URL")
		r.printUsage(errOut)
		return 2
	}
	keys, err := loadKeyRing(keysPath)
	if err != nil {
		fmt.Fprintln(errOut, "加载密钥失败:", err)
		return 1
	}
	entries, err := install.FetchRepoIndex(context.Background(), url, keys, requireRepo)
	if err != nil {
		fmt.Fprintln(errOut, "读取仓库失败:", err)
		return 1
	}
	if asJSON {
		b, err := json.MarshalIndent(map[string]any{"ok": true, "entries": entries}, "", "  ")
		if err != nil {
			fmt.Fprintln(errOut, "序列化失败:", err)
			return 1
		}
		fmt.Fprintln(out, string(b))
		return 0
	}
	if len(entries) == 0 {
		fmt.Fprintln(out, "仓库: (空)")
		return 0
	}
	fmt.Fprintf(out, "仓库插件(%d):\n", len(entries))
	for _, e := range entries {
		fmt.Fprintf(out, "  %s@%s dir=%s\n", e.ID, e.Version, e.Dir)
	}
	return 0
}

func (r Runner) Update(args []string, out, errOut io.Writer) int {
	id := ""
	repo := ""
	repoURL := ""
	dest := ""
	keysPath := ""
	require := false
	requireRepo := false
	yes := false
	bad := ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-repo":
			if i+1 >= len(args) {
				bad = "-repo 缺少目录参数"
				break
			}
			repo = args[i+1]
			i++
		case a == "-repo-url":
			if i+1 >= len(args) {
				bad = "-repo-url 缺少 URL 参数"
				break
			}
			repoURL = args[i+1]
			i++
		case a == "-dest":
			if i+1 >= len(args) {
				bad = "-dest 缺少目录参数"
				break
			}
			dest = args[i+1]
			i++
		case a == "-keys":
			if i+1 >= len(args) {
				bad = "-keys 缺少文件参数"
				break
			}
			keysPath = args[i+1]
			i++
		case a == "-require-signature":
			require = true
		case a == "-require-repo-signature":
			requireRepo = true
		case a == "-yes":
			yes = true
		case strings.HasPrefix(a, "-"):
			bad = "未知参数 " + a
		default:
			if id != "" {
				bad = "多余的参数 " + a
			} else {
				id = a
			}
		}
		if bad != "" {
			break
		}
	}
	if bad != "" {
		fmt.Fprintln(errOut, bad)
		r.printUsage(errOut)
		return 2
	}
	if id == "" || (repo == "" && repoURL == "") || dest == "" || (repo != "" && repoURL != "") {
		fmt.Fprintln(errOut, "需要插件 id、且 -repo 与 -repo-url 二选一、-dest 安装根")
		r.printUsage(errOut)
		return 2
	}
	if repoURL != "" {
		return r.runRemoteUpdate(id, repoURL, dest, keysPath, require, requireRepo, yes, out, errOut)
	}
	keys, err := loadKeyRing(keysPath)
	if err != nil {
		fmt.Fprintln(errOut, "加载密钥失败:", err)
		return 1
	}
	opts := install.Options{Keys: keys, RequireSignature: require, RepoKeys: keys, RequireRepoSignature: requireRepo}
	preview, err := install.PreviewRepoUpdate(repo, id, opts)
	if err != nil {
		fmt.Fprintln(errOut, "校验仓库版本失败:", err)
		return 1
	}
	if !consent(preview, yes, out, errOut) {
		return 2
	}
	info, err := install.UpdateFromRepo(repo, id, dest, opts)
	if err != nil {
		fmt.Fprintln(errOut, "更新失败:", err)
		return 1
	}
	fmt.Fprintf(out, "已更新: %s@%s → %s\n", info.ID, info.Version, info.Dir)
	return 0
}

// runRemoteUpdate 从在线仓库更新:先预览/同意,再下载 artifact 安装。
func (r Runner) runRemoteUpdate(id, repoURL, dest, keysPath string, require, requireRepo, yes bool, out, errOut io.Writer) int {
	keys, err := loadKeyRing(keysPath)
	if err != nil {
		fmt.Fprintln(errOut, "加载密钥失败:", err)
		return 1
	}
	opts := install.Options{
		Keys: keys, RequireSignature: require,
		RepoKeys: keys, RequireRepoSignature: requireRepo,
	}
	preview, err := install.PreviewRemoteUpdate(context.Background(), repoURL, id, opts)
	if err != nil {
		fmt.Fprintln(errOut, "校验在线版本失败:", err)
		return 1
	}
	if !consent(preview, yes, out, errOut) {
		return 2
	}
	info, err := install.UpdateFromRemote(context.Background(), repoURL, id, dest, opts)
	if err != nil {
		fmt.Fprintln(errOut, "更新失败:", err)
		return 1
	}
	fmt.Fprintf(out, "已更新: %s@%s → %s\n", info.ID, info.Version, info.Dir)
	return 0
}

func (r Runner) Rollback(args []string, out, errOut io.Writer) int {
	id := ""
	dest := ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-dest":
			if i+1 >= len(args) {
				fmt.Fprintln(errOut, "-dest 缺少目录参数")
				r.printUsage(errOut)
				return 2
			}
			dest = args[i+1]
			i++
		case strings.HasPrefix(a, "-"):
			fmt.Fprintln(errOut, "未知参数 "+a)
			r.printUsage(errOut)
			return 2
		default:
			if id != "" {
				fmt.Fprintln(errOut, "多余的参数 "+a)
				r.printUsage(errOut)
				return 2
			}
			id = a
		}
	}
	if id == "" || dest == "" {
		fmt.Fprintln(errOut, "需要插件 id 与 -dest 安装根目录")
		r.printUsage(errOut)
		return 2
	}
	version, err := install.Rollback(dest, id)
	if err != nil {
		fmt.Fprintln(errOut, "回滚失败:", err)
		return 1
	}
	fmt.Fprintf(out, "已回滚: %s → %s\n", id, version)
	return 0
}

// cmdList 列出安装根目录的索引。
func (r Runner) List(args []string, out, errOut io.Writer) int {
	dest := ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-dest":
			if i+1 >= len(args) {
				fmt.Fprintln(errOut, "-dest 缺少目录参数")
				r.printUsage(errOut)
				return 2
			}
			dest = args[i+1]
			i++
		case strings.HasPrefix(a, "-"):
			fmt.Fprintln(errOut, "未知参数 "+a)
			r.printUsage(errOut)
			return 2
		default:
			fmt.Fprintln(errOut, "多余的参数 "+a)
			r.printUsage(errOut)
			return 2
		}
	}
	if dest == "" {
		fmt.Fprintln(errOut, "缺少 -dest 安装根目录")
		r.printUsage(errOut)
		return 2
	}
	entries, err := install.List(dest)
	if err != nil {
		fmt.Fprintln(errOut, "读取索引失败:", err)
		return 1
	}
	if len(entries) == 0 {
		fmt.Fprintln(out, "已安装插件: (空)")
		return 0
	}
	fmt.Fprintf(out, "已安装插件(%d):\n", len(entries))
	for _, e := range entries {
		capsList := strings.Join(e.Caps, ", ")
		if capsList == "" {
			capsList = "(无)"
		}
		fmt.Fprintf(out, "  %s@%s trust=%s signed=%v caps=%s\n", e.ID, e.Version, e.Trust, e.Signed, capsList)
	}
	return 0
}

func parseInstallArgs(args []string) (dir, dest, keys string, require, yes, keep bool, bad string) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-dest":
			if i+1 >= len(args) {
				return "", "", "", false, false, false, "-dest 缺少目录参数"
			}
			dest = args[i+1]
			i++
		case a == "-keys":
			if i+1 >= len(args) {
				return "", "", "", false, false, false, "-keys 缺少文件参数"
			}
			keys = args[i+1]
			i++
		case a == "-require-signature":
			require = true
		case a == "-yes":
			yes = true
		case a == "-keep":
			keep = true
		case strings.HasPrefix(a, "-"):
			return "", "", "", false, false, false, "未知参数 " + a
		default:
			if dir != "" {
				return "", "", "", false, false, false, "多余的参数 " + a
			}
			dir = a
		}
	}
	if dir == "" {
		return "", "", "", false, false, false, "需要给出插件目录"
	}
	if dest == "" {
		return "", "", "", false, false, false, "缺少 -dest 安装根目录"
	}
	return dir, dest, keys, require, yes, keep, ""
}

func (r Runner) Install(args []string, out, errOut io.Writer) int {
	dir, dest, keysPath, require, yes, keep, bad := parseInstallArgs(args)
	if bad != "" {
		fmt.Fprintln(errOut, bad)
		r.printUsage(errOut)
		return 2
	}
	keys, err := loadKeyRing(keysPath)
	if err != nil {
		fmt.Fprintln(errOut, "加载密钥失败:", err)
		return 1
	}
	preview, err := install.VerifyDir(dir, install.Options{Keys: keys, RequireSignature: require})
	if err != nil {
		fmt.Fprintln(errOut, "校验失败:", err)
		return 1
	}
	if keep {
		fmt.Fprintln(errOut, "-keep 只用于 upgrade")
		return 2
	}
	if !consent(preview, yes, out, errOut) {
		return 2
	}
	info, err := install.Install(dir, dest, install.Options{Keys: keys, RequireSignature: require})
	if err != nil {
		fmt.Fprintln(errOut, "安装失败:", err)
		return 1
	}
	fmt.Fprintf(out, "已安装: %s@%s → %s(信任 %s,已签名 %v)\n", info.ID, info.Version, info.Dir, info.Trust, info.Signed)
	return 0
}
