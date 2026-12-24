// 本文件是 mmnode 的宿主侧默认值与派生逻辑:把「程序语义」翻译成 jsrt 的配置。
//
// 为什么集中在这里:CLI、嵌入宿主、测试三条路都要传同一套 Options,默认值若各写一份,
// 同一份脚本在三种入口下会有三种能力面。
package mmnode

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/issueye/ada_jsrt/jsrt"
)

// virtualExecPath 是脚本看到的 process.execPath 与 argv[0]。
//
// 它是虚拟值而不是宿主二进制的绝对路径:脚本不需要知道装在哪,
// 也不该靠它去拼「同目录下的资源」(那是 node:fs 的活)。
const virtualExecPath = "/mmnode"

// DefaultPermissions 返回「跑自己的代码」的默认能力面(像 `go run`)。
//
// 与插件宿主的区别写在文档里:插件的默认值是全拒绝,程序宿主是可以读写、
// 可以联网、不能起子进程。要收紧由 CLI 的 flag 覆盖,而不是改这个函数。
func DefaultPermissions(root, mount, cwd string) jsrt.Permissions {
	if mount == "" {
		mount = "/workspace"
	}
	if cwd == "" {
		cwd = mount
	}
	return jsrt.Permissions{
		FS: jsrt.FSPermission{
			Enabled: true,
			Root:    root,
			Mount:   mount,
			Cwd:     cwd,
			Access:  jsrt.FSReadWrite,
			// Allow 为空时 moejs 只受 os.Root 约束;这里显式写出来是为了让
			// `ada inspect` 与审计能看见「允许的范围」,而不是靠默认语义。
			Allow: []string{mount + "/**"},
		},
		// 程序需要 PATH/HOME 才能跑外部命令与读取配置;Set 只改进程内视图。
		Env: jsrt.EnvPermission{Allow: []string{"*"}, Set: true},
	}
}

// permissionsOf 返回生效的权限:调用方给了就用调用方的,否则用默认。
func permissionsOf(opts Options) jsrt.Permissions {
	if opts.Permissions.FS.Enabled || opts.Permissions.Net.Enabled ||
		opts.Permissions.Child.Enabled || len(opts.Permissions.Env.Allow) > 0 {
		return normalizePermissions(opts.Permissions, opts)
	}
	return DefaultPermissions(rootOf(opts), mountOf(opts), cwdOf(opts))
}

// normalizePermissions 补齐调用方可能漏掉的字段。
//
// FS 只给 Access 不给 Root 是常见写法(测试与小工具),这里补上,而不是让 jsrt 报
// 「Root 不能为空」——那是执行层的校验,宿主有责任把配置补全。
func normalizePermissions(p jsrt.Permissions, opts Options) jsrt.Permissions {
	if p.FS.Enabled {
		if strings.TrimSpace(p.FS.Root) == "" {
			p.FS.Root = rootOf(opts)
		}
		if strings.TrimSpace(p.FS.Mount) == "" {
			p.FS.Mount = mountOf(opts)
		}
		if strings.TrimSpace(p.FS.Cwd) == "" {
			p.FS.Cwd = p.FS.Mount
		}
	}
	return p
}

// limitsOf 返回生效的配额:零值取默认(内存 256 MiB、启动 30s、CPU 忙碌 30s)。
// CPUBudget 负值是「显式不限」的哨兵(CLI --cpu-budget 0),翻译成 jsrt 的零值;
// 内存/启动没有不限档位,零与负都取默认(与既有行为一致)。
func limitsOf(opts Options) jsrt.Limits {
	l := opts.Limits
	if l.MemoryBytes <= 0 {
		l.MemoryBytes = DefaultMemoryBytes
	}
	if l.StartupTimeout <= 0 {
		l.StartupTimeout = DefaultStartupTimeout
	}
	switch {
	case l.CPUBudget < 0:
		l.CPUBudget = 0
	case l.CPUBudget == 0:
		l.CPUBudget = DefaultCPUBudget
	}
	return l
}

// rootOf 返回宿主的真实根(已归一为绝对路径);解析失败时退回进程 cwd。
func rootOf(opts Options) string {
	root, err := absRoot(opts.Root)
	if err != nil {
		if abs, aerr := filepath.Abs("."); aerr == nil {
			return abs
		}
		return "."
	}
	return root
}

// consoleStream 把 console 的输出落到正确的流。
//
// 现在由 jsrt.Print 直接给出 (stream, text):console 的 "out"/"err" 分流不需要
// 在宿主侧重解析参数表。这个包装留着是为了 CLI 只挂一个 sink 时也能分流。
//
//lint:ignore U1000 预留给 mmnode serve 的单 sink CLI(设计 §4.4),目前无调用点
func consoleStream(stream, text string) (string, string) {
	if stream != "out" {
		return "err", text
	}
	return "out", text
}

// stderrWriter 是 console 与 ctx.log 的默认落点。
//
// 不用 os.Stdout:serve 模式下 stdout 是 IPC 通道(见设计 §4.4),
// 日志混进去会让对端的行解析直接出事故。程序模式的 stdout 由 CLI 决定。
//
//lint:ignore U1000 预留给 mmnode serve(设计 §4.4),目前无调用点
func stderrWriter() *os.File { return os.Stderr }
