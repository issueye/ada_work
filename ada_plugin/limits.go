package ada_plugin

// UI 插件限额定义(批2):宿主策略,不进 plugin.json 清单——
// 作者不能靠改清单给自己扩额,consent 面也不展示它;宿主按信任
// 等级选档,装载期查产物限额、运行期查节点/handler/订阅/定时器
// 与 host 调用频率。数值是宿主可调策略,这里给四档默认值:
// builtin/official 全面(高额),verified 居中,third-party 裁剪
// + 低额。未知 trust 一律按 third-party(deny-by-default)。

import "fmt"

// UILimits 是一档 UI 插件限额。零值字段表示该项不限(只应由
// builtin 档内部使用;对外选档走 LimitsForTrust)。
type UILimits struct {
	// 产物限额(装载期,CheckArtifact):
	MaxArtifactBytes int64 // ui.manifest.json 文件表总字节
	MaxFiles         int   // 产物文件数
	MaxComponents    int   // 组件数
	// 运行期限额(每插件,宿主桥/ada_tsx Security.Limits 执行):
	MaxNodes         int // 同时挂载的 JSX 节点(每 session)
	MaxHandlers      int // 事件/快捷键/回调 handler(每 session)
	MaxSubscriptions int // onEvent 订阅(每 session)
	MaxTimers        int // 活跃定时器(每 session)
	// host 调用频率(令牌桶,宿主 dispatch 执行):
	HostCallsPerSecond float64
	HostCallBurst      int
	// JS 堆与单轮执行(ada_tsx Options/Security 执行):
	MemoryBytes int64 // 0 = ada_tsx 默认 64MiB;-1 = 不限
	// ExecTimeoutMs 是单轮同步 JS 硬上限(批5 流畅预算分工:
	// 50ms 软预算只明示慢插件不打断,硬上限到期 Interrupt
	// 降级该组件,不停轮)。旧值 builtin 10s/其余 5s 在 UI
	// 作用域等于冻结窗口,收紧为 2s/1s;模块装载另有
	// max(硬上限,5s) 装载预算,不误杀大包解析。
	ExecTimeoutMs int // 0 = ada_tsx 默认 5s;-1 = 不限
}

// LimitsForTrust 按信任等级返回限额档。trust 词表与 ada_go caps
// 一致(builtin/official/verified/third-party);本包不依赖 caps,
// 字符串对齐,未知值按 third-party。
func LimitsForTrust(trust string) UILimits {
	switch trust {
	case "builtin", "official":
		return UILimits{
			MaxArtifactBytes: 32 << 20, MaxFiles: 256, MaxComponents: 128,
			MaxNodes: 50000, MaxHandlers: 10000, MaxSubscriptions: 1024, MaxTimers: 1024,
			HostCallsPerSecond: 200, HostCallBurst: 400,
			MemoryBytes: 256 << 20, ExecTimeoutMs: 2000,
		}
	case "verified":
		return UILimits{
			MaxArtifactBytes: 8 << 20, MaxFiles: 128, MaxComponents: 64,
			MaxNodes: 20000, MaxHandlers: 4000, MaxSubscriptions: 512, MaxTimers: 512,
			HostCallsPerSecond: 60, HostCallBurst: 120,
			MemoryBytes: 128 << 20, ExecTimeoutMs: 1000,
		}
	default: // third-party 与未知
		return UILimits{
			MaxArtifactBytes: 2 << 20, MaxFiles: 64, MaxComponents: 32,
			MaxNodes: 5000, MaxHandlers: 1000, MaxSubscriptions: 128, MaxTimers: 128,
			HostCallsPerSecond: 20, HostCallBurst: 40,
			MemoryBytes: 64 << 20, ExecTimeoutMs: 1000,
		}
	}
}

// CheckArtifact 按限额查产物清单声明(字节/文件数/组件数)。
// 在 Verify(文件哈希)之后、装载之前调用;超限明示拒绝,不截断。
func (l UILimits) CheckArtifact(m *Manifest) error {
	if m == nil {
		return fmt.Errorf("%s: 产物清单为 nil", CodeArtifact)
	}
	if l.MaxFiles > 0 && len(m.Files) > l.MaxFiles {
		return fmt.Errorf("%s: 产物文件数 %d 超过限额 %d(宿主策略,按信任等级)", CodeArtifact, len(m.Files), l.MaxFiles)
	}
	if l.MaxComponents > 0 && len(m.Components) > l.MaxComponents {
		return fmt.Errorf("%s: 组件数 %d 超过限额 %d(宿主策略,按信任等级)", CodeArtifact, len(m.Components), l.MaxComponents)
	}
	if l.MaxArtifactBytes > 0 && m.TotalBytes() > l.MaxArtifactBytes {
		return fmt.Errorf("%s: 产物总字节 %d 超过限额 %d(宿主策略,按信任等级;大文件走 assets)", CodeArtifact, m.TotalBytes(), l.MaxArtifactBytes)
	}
	return nil
}
