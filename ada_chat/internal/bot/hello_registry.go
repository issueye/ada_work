package bot

// hello 扩展登记表:声明与 handler 注册的单一出处(注册即声明)。
// 方法名字面量单源在 seam/control 词表(批 4),本表只引用常量;
// TS helper 的 invoke 字面量由 sdkgen 门禁扫描核对在词表内。
//
// 以前桌面 hello 扩展列表(engine.go)、网关 hello 扩展列表
// (rpc_link_gateway.go)与 handler 注册(supervisor.bindRPC、网关
// startBots)是三份手写清单,改一处漏一处就会出现「声明了没 handler」
// (插件每轮报未知反向方法)或「有 handler 没声明」(工具误判宿主不支持)。
// 现在每条扩展只在这里登记一次:
//   - Names 是 hello 里声明的扩展名(一条登记可带两个名字,如
//     terminal/host.pty 是同一套 PTY handler 的新旧两个声明名);
//   - Declare 是在哪一侧声明(桌面连接 / 网关子 agent 连接),两侧的
//     hello 扩展列表都从登记表生成,不再手写;
//   - registerDesktop / registerGateway 是该侧的 handler 注册函数,
//     bindRPC 与网关 startBots 只遍历登记表,不再逐方法写死;
//   - Methods 是静态方法名全集,Prefix 是动态方法族(sidecar
//     hello.methods 决定,如 host.pty.* / host.computer.*)。
//
// 门禁(validateHelloRegistry + 注册期核对,见 hello_registry_test.go):
// 声明了必须有同侧 handler;注册了 handler 却不声明必须写明理由
// (ForwardNote,如网关把 ask.request 转发给手机、但不向 agent 声明
// ask 能力,保持既有口径);实际注册的方法名必须落在登记的
// Methods/Prefix 内,静态方法必须全部注册到。
//
// 协议核心方法 session.permission 不是扩展,不进登记表:它在
// bindRPC / 网关 startBots 里单独注册,核对时按核心方法放行。

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// helloSide 是 hello 声明/注册所在的一侧:桌面直连的 agent 进程,或
// 网关为移动端聚合起的子 agent 进程。两侧能力面不同(网关只声明
// host.computer 与 memory),登记表用位掩码表达可见性。
type helloSide int

const (
	sideDesktop helloSide = 1 << iota
	sideGateway
)

func (s helloSide) has(want helloSide) bool { return s&want != 0 }

func (s helloSide) label() string {
	switch s {
	case sideDesktop:
		return "桌面"
	case sideGateway:
		return "网关"
	default:
		return "未知侧"
	}
}

// helloRegistrar 是 handler 注册面:engine 与 client.Client 都满足。
// 登记表的注册函数只依赖它,测试可用记录型 registrar 核对方法全集。
type helloRegistrar interface {
	Handle(method string, h client.Handler)
}

// recordingRegistrar 记录实际注册的方法名并透传给下一层;注册期核对
// 靠它发现「登记表外的方法」与「登记了却没注册到的静态方法」。
type recordingRegistrar struct {
	next    helloRegistrar
	methods []string
}

func (r *recordingRegistrar) Handle(method string, h client.Handler) {
	r.methods = append(r.methods, method)
	if r.next != nil {
		r.next.Handle(method, h)
	}
}

// helloExtension 是一条扩展登记:声明名、声明侧、方法全集与两侧注册函数。
type helloExtension struct {
	Names   []string
	Declare helloSide
	Methods []string
	// GatewayMethods 非空时是网关侧的静态方法全集(替代 Methods):
	// ask 在桌面注册 ask.request+notify,网关只转发 ask.request。
	GatewayMethods []string
	Prefix         string
	// ForwardNote 说明「注册了 handler 却不在该侧声明」的理由;没有
	// 理由的未声明注册会被门禁拒绝。为空表示注册侧与声明侧一致。
	ForwardNote     string
	registerDesktop func(s *Supervisor, r *instance, reg helloRegistrar)
	registerGateway func(g *rpcLinkGateway, reg helloRegistrar, botID int)
}

// registerSides 是实际有注册函数的一侧集合。
func (e helloExtension) registerSides() helloSide {
	var sides helloSide
	if e.registerDesktop != nil {
		sides |= sideDesktop
	}
	if e.registerGateway != nil {
		sides |= sideGateway
	}
	return sides
}

// methodsFor 是某一侧的静态方法全集。
func (e helloExtension) methodsFor(side helloSide) []string {
	if side == sideGateway && len(e.GatewayMethods) > 0 {
		return e.GatewayMethods
	}
	return e.Methods
}

// ownsMethod 报告方法名是否落在这条登记该侧的 Methods/Prefix 内。
func (e helloExtension) ownsMethod(side helloSide, method string) bool {
	for _, m := range e.methodsFor(side) {
		if m == method {
			return true
		}
	}
	return e.Prefix != "" && strings.HasPrefix(method, e.Prefix)
}

// helloExtensions 是全部反向扩展的登记表,顺序即桌面 hello 的声明顺序。
// 新增扩展只加一条登记:声明列表、handler 注册与门禁核对自动跟上。
var helloExtensions = []helloExtension{
	{
		// 机器人列表与跨机器人发消息:会话绑定决定发送方,模型只能选
		// 目标,不能冒充别的机器人。
		Names:   []string{"bot"},
		Declare: sideDesktop,
		Methods: []string{
			control.MethodBotList, control.MethodBotSend, control.MethodBotRead, control.MethodBotSearch,
			control.MethodBotAdd, control.MethodBotTemplates, control.MethodBotUpdate, control.MethodBotWake,
		},
		registerDesktop: func(s *Supervisor, r *instance, reg helloRegistrar) {
			reg.Handle(control.MethodBotList, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotList(r, params)
			})
			reg.Handle(control.MethodBotSend, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotSend(r, params)
			})
			reg.Handle(control.MethodBotRead, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotRead(r, params)
			})
			reg.Handle(control.MethodBotSearch, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotSearch(r, params)
			})
			reg.Handle(control.MethodBotAdd, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotAdd(r, params)
			})
			reg.Handle(control.MethodBotTemplates, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotTemplates(r, params)
			})
			reg.Handle(control.MethodBotUpdate, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotUpdate(r, params)
			})
			reg.Handle(control.MethodBotWake, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotWake(r, params)
			})
		},
	},
	{
		// 编排扩展:身份由会话绑定确定,leader 即调用方,模型不能伪造。
		Names:   []string{"bot.task"},
		Declare: sideDesktop,
		Methods: []string{
			control.MethodBotTaskCreate, control.MethodBotTaskInfo, control.MethodBotTaskAssign,
			control.MethodBotTaskList, control.MethodBotTaskProgress, control.MethodBotTaskSteer,
			control.MethodBotTaskResult, control.MethodBotTaskCancel, control.MethodBotTaskResolve,
			control.MethodBotTaskStopSession,
		},
		registerDesktop: func(s *Supervisor, r *instance, reg helloRegistrar) {
			reg.Handle(control.MethodBotTaskCreate, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotTaskCreate(r, params)
			})
			reg.Handle(control.MethodBotTaskInfo, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotTaskInfo(r, params)
			})
			reg.Handle(control.MethodBotTaskAssign, func(ctx context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotTaskAssign(r, ctx, params)
			})
			reg.Handle(control.MethodBotTaskList, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotTaskList(r, params)
			})
			reg.Handle(control.MethodBotTaskProgress, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotTaskProgress(r, params)
			})
			reg.Handle(control.MethodBotTaskSteer, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotTaskSteer(r, params)
			})
			reg.Handle(control.MethodBotTaskResult, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotTaskResult(r, params)
			})
			reg.Handle(control.MethodBotTaskCancel, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotTaskCancel(r, params)
			})
			reg.Handle(control.MethodBotTaskResolve, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotTaskResolve(r, params)
			})
			reg.Handle(control.MethodBotTaskStopSession, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBotTaskStopSession(r, params)
			})
		},
	},
	{
		// 向用户提问/发通知。网关侧注册 ask.request 是把提问转发给
		// 手机回答,不向子 agent 声明 ask 能力(既有口径:移动端会话
		// 里提问工具的可见性不由网关声明决定),故 ForwardNote 明示。
		Names:          []string{"ask"},
		Declare:        sideDesktop,
		Methods:        []string{control.MethodAsk, control.MethodNotify},
		GatewayMethods: []string{control.MethodAsk},
		ForwardNote:    "网关把 ask.request 转发给手机,不向子 agent 声明 ask",
		registerDesktop: func(s *Supervisor, r *instance, reg helloRegistrar) {
			reg.Handle(control.MethodAsk, func(ctx context.Context, params json.RawMessage) (any, error) {
				return s.rpcAsk(r, ctx, params)
			})
			reg.Handle(control.MethodNotify, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcNotify(r, params)
			})
		},
		registerGateway: func(g *rpcLinkGateway, reg helloRegistrar, botID int) {
			reg.Handle(control.MethodAsk, func(ctx context.Context, params json.RawMessage) (any, error) {
				return g.forwardReverse(ctx, botID, control.MethodAsk, params)
			})
		},
	},
	{
		// A2UI v1.0 声明式界面:a2ui-helper 的 a2ui_render 工具经
		// a2ui.render 下发 surface,桌面弹窗渲染并等用户动作。
		// 只在桌面声明——移动端无渲染器,网关不转发,工具在无扩展
		// 时明示拒绝不假装渲染。口径见 ada_go/docs/a2ui.md。
		Names:   []string{"a2ui"},
		Declare: sideDesktop,
		Methods: []string{control.MethodA2UIRender},
		registerDesktop: func(s *Supervisor, r *instance, reg helloRegistrar) {
			reg.Handle(control.MethodA2UIRender, func(ctx context.Context, params json.RawMessage) (any, error) {
				return s.rpcA2UIRender(r, ctx, params)
			})
		},
	},
	{
		// 里程碑进收件箱(批 2):agent 侧插件把自己的里程碑报进
		// 后台任务收件箱,去重/合并/静默/上限留宿主;kind 命名
		// 空间化 plugin:<id>/<kind>,归属会话绑定的机器人。只在
		// 桌面声明(收件箱是桌面状态,网关不聚合),与 bus 同口径。
		Names:   []string{"inbox"},
		Declare: sideDesktop,
		Methods: []string{control.MethodInboxRecord},
		registerDesktop: func(s *Supervisor, r *instance, reg helloRegistrar) {
			reg.Handle(control.MethodInboxRecord, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcInboxRecord(r, params)
			})
		},
	},
	{
		// 汇报段+preamble 段贡献(批 3):agent 侧插件在 turn-end
		// 前给本轮汇报加一段内容(report.section,判定字段不开放)、
		// 注册桌面 preamble 段并预提交文本(preamble.register/set,
		// 顺序带只许内置判定段之后)。只在桌面声明(汇报/preamble
		// 是桌面 turn 层状态),与 inbox 同口径。
		Names:   []string{"report", "preamble"},
		Declare: sideDesktop,
		Methods: []string{control.MethodReportSection, control.MethodPreambleRegister, control.MethodPreambleSet},
		registerDesktop: func(s *Supervisor, r *instance, reg helloRegistrar) {
			reg.Handle(control.MethodReportSection, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcReportSection(r, params)
			})
			reg.Handle(control.MethodPreambleRegister, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcPreambleRegister(r, params)
			})
			reg.Handle(control.MethodPreambleSet, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcPreambleSet(r, params)
			})
		},
	},
	{
		// 消息总线:发布/订阅/取走。身份由会话绑定决定,模型只能选
		// 主题与内容。
		Names:   []string{"bus"},
		Declare: sideDesktop,
		Methods: []string{
			control.MethodBusPublish, control.MethodBusSubscribe, control.MethodBusUnsubscribe,
			control.MethodBusList, control.MethodBusDrain,
		},
		registerDesktop: func(s *Supervisor, r *instance, reg helloRegistrar) {
			reg.Handle(control.MethodBusPublish, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBusPublish(r, params)
			})
			reg.Handle(control.MethodBusSubscribe, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBusSubscribe(r, params)
			})
			reg.Handle(control.MethodBusUnsubscribe, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBusUnsubscribe(r, params)
			})
			reg.Handle(control.MethodBusList, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBusList(r, params)
			})
			reg.Handle(control.MethodBusDrain, func(_ context.Context, params json.RawMessage) (any, error) {
				return s.rpcBusDrain(r, params)
			})
		},
	},
	{
		// 统一记忆:桌面按会话绑定解析身份,网关按连接绑定的机器人
		// 解析。两侧都声明——缺了它移动端会话里 memory auto-recall
		// 每轮报未知反向方法、回顾误判宿主没有统一记忆。
		Names:   []string{"memory"},
		Declare: sideDesktop | sideGateway,
		Methods: []string{
			control.MethodMemorySearch, control.MethodMemoryWrite, control.MethodMemoryRead,
			control.MethodMemoryUpdate, control.MethodMemoryForget, control.MethodMemoryList,
			control.MethodMemoryStats,
		},
		registerDesktop: func(s *Supervisor, r *instance, reg helloRegistrar) {
			s.handleMemory(reg)
		},
		registerGateway: func(g *rpcLinkGateway, reg helloRegistrar, botID int) {
			g.s.registerMemoryHandlers(func(method string, h func(json.RawMessage) (any, error)) {
				reg.Handle(method, func(_ context.Context, params json.RawMessage) (any, error) { return h(params) })
			}, botID)
		},
	},
	{
		// 技能回顾落盘:只能写自己的机器人私有技能目录。
		Names:   []string{"skill"},
		Declare: sideDesktop,
		Methods: []string{control.MethodSkillWrite, control.MethodSkillTouch, control.MethodSkillList},
		registerDesktop: func(s *Supervisor, r *instance, reg helloRegistrar) {
			s.handleSkill(r, reg)
		},
	},
	{
		// PTY 终端:terminal 与 host.pty 是同一套 handler 的两个声明
		// 名(前者是能力名,后者是方法命名空间),方法表来自 ada_kako
		// 进程 hello.methods,宿主未就绪时一个都不注册(既有口径)。
		Names:   []string{"terminal", "host.pty"},
		Declare: sideDesktop,
		Prefix:  control.MethodPrefixHostPTY,
		registerDesktop: func(s *Supervisor, r *instance, reg helloRegistrar) {
			s.handleTerminal(r, reg)
		},
	},
	{
		// computer_use:方法表以进程 hello.methods 为准、协议表兜底,
		// 两侧都声明,移动端会话里 computer 工具同样可用。
		Names:   []string{"host.computer"},
		Declare: sideDesktop | sideGateway,
		Prefix:  control.MethodPrefixHostComputer,
		registerDesktop: func(s *Supervisor, r *instance, reg helloRegistrar) {
			s.handleComputer(r, reg)
		},
		registerGateway: func(g *rpcLinkGateway, reg helloRegistrar, botID int) {
			g.handleGatewayComputer(reg)
		},
	},
	{
		// 项目索引:ada_index 独立进程的反向面。root 由会话绑定解析
		// (模型自带 root 被拒),两侧都声明,移动端会话同样可用;
		// 进程缺失/index-helper 停用时 handler 报明确错误供回退
		// search_files。静态方法表,不随进程 hello.methods 变化。
		Names:   []string{"index"},
		Declare: sideDesktop | sideGateway,
		Methods: []string{control.MethodIndexSearch, control.MethodIndexTouch, control.MethodIndexStatus},
		registerDesktop: func(s *Supervisor, r *instance, reg helloRegistrar) {
			s.handleIndexDesktop(r, reg)
		},
		registerGateway: func(g *rpcLinkGateway, reg helloRegistrar, botID int) {
			g.handleIndexGateway(reg, botID)
		},
	},
}

// helloExtensionNames 生成某一侧的 hello 扩展声明列表(登记顺序)。
// agent 侧据此在能力声明里体现 bot/bot.task/ask/terminal 等,工具才
// 敢调用(只是声明,不是门禁,ADR 0026 §2.4)。
func helloExtensionNames(side helloSide) []string {
	var out []string
	for _, e := range helloExtensions {
		if e.Declare.has(side) {
			out = append(out, e.Names...)
		}
	}
	return out
}

// registerHelloDesktop 把登记表里全部桌面侧 handler 注册到 reg,并核对
// 实际注册的方法全集与登记一致;不一致打日志报错(启动期可见,不静默)。
func registerHelloDesktop(s *Supervisor, r *instance, reg helloRegistrar) {
	rec := &recordingRegistrar{next: reg}
	for _, e := range helloExtensions {
		if e.registerDesktop != nil {
			e.registerDesktop(s, r, rec)
		}
	}
	if err := checkRegisteredMethods(sideDesktop, rec.methods); err != nil {
		log.Printf("[hello] 桌面扩展登记核对失败: %v", err)
	}
}

// registerHelloGateway 把登记表里全部网关侧 handler 注册到 reg(某个
// 子 agent 连接),核对口径与桌面侧一致。
func registerHelloGateway(g *rpcLinkGateway, reg helloRegistrar, botID int) {
	rec := &recordingRegistrar{next: reg}
	for _, e := range helloExtensions {
		if e.registerGateway != nil {
			e.registerGateway(g, rec, botID)
		}
	}
	if err := checkRegisteredMethods(sideGateway, rec.methods); err != nil {
		log.Printf("[hello] 网关扩展登记核对失败: %v", err)
	}
}

// checkRegisteredMethods 核对一侧实际注册的方法名:每个都必须落在某条
// 登记的 Methods/Prefix 内(有 handler 未登记即报错),且该侧登记的
// 静态方法必须全部注册到(登记了没 handler 即报错)。动态 Prefix 族
// 允许零个(sidecar 宿主未就绪时整族不注册,是既有口径)。
func checkRegisteredMethods(side helloSide, registered []string) error {
	return checkRegisteredMethodsIn(helloExtensions, side, registered)
}

func checkRegisteredMethodsIn(reg []helloExtension, side helloSide, registered []string) error {
	seen := map[string]bool{}
	for _, method := range registered {
		if seen[method] {
			return fmt.Errorf("%s侧方法 %q 重复注册", side.label(), method)
		}
		seen[method] = true
		owned := false
		for _, e := range reg {
			if e.registerSides().has(side) && e.ownsMethod(side, method) {
				owned = true
				break
			}
		}
		if !owned {
			return fmt.Errorf("%s侧方法 %q 有 handler 但未在 hello 登记表登记", side.label(), method)
		}
	}
	for _, e := range reg {
		if !e.registerSides().has(side) {
			continue
		}
		for _, method := range e.methodsFor(side) {
			if !seen[method] {
				return fmt.Errorf("%s侧扩展 %q 登记的方法 %q 没有注册到 handler", side.label(), e.Names, method)
			}
		}
	}
	return nil
}

// validateHelloRegistry 校验登记表本身:声明名唯一、声明侧必须有同侧
// handler、未声明侧的注册必须有 ForwardNote、静态方法不跨条目重复、
// 每条登记至少有静态方法或动态前缀。门禁测试与注册期核对共用它。
func validateHelloRegistry(reg []helloExtension) error {
	names := map[string]bool{}
	methods := map[string]string{}
	for _, e := range reg {
		if len(e.Names) == 0 {
			return fmt.Errorf("hello 登记条目缺少声明名")
		}
		for _, name := range e.Names {
			if strings.TrimSpace(name) == "" {
				return fmt.Errorf("hello 登记条目声明名为空")
			}
			if names[name] {
				return fmt.Errorf("hello 扩展名 %q 重复登记", name)
			}
			names[name] = true
		}
		if e.Declare == 0 {
			return fmt.Errorf("hello 扩展 %q 没有声明侧", e.Names)
		}
		for _, side := range []helloSide{sideDesktop, sideGateway} {
			if e.Declare.has(side) && !e.registerSides().has(side) {
				return fmt.Errorf("hello 扩展 %q 在%s侧声明了却没有 handler", e.Names, side.label())
			}
			if e.registerSides().has(side) && !e.Declare.has(side) && e.ForwardNote == "" {
				return fmt.Errorf("hello 扩展 %q 在%s侧注册了 handler 却未声明,且没写理由", e.Names, side.label())
			}
		}
		if len(e.Methods) == 0 && e.Prefix == "" {
			return fmt.Errorf("hello 扩展 %q 既没有静态方法也没有动态前缀", e.Names)
		}
		for _, method := range append(append([]string(nil), e.Methods...), e.GatewayMethods...) {
			if owner, dup := methods[method]; dup && owner != strings.Join(e.Names, "/") {
				return fmt.Errorf("hello 方法 %q 同时登记在 %q 与 %q", method, owner, e.Names)
			}
			methods[method] = strings.Join(e.Names, "/")
		}
	}
	return nil
}

// desktopHello 是桌面连接的 hello 请求:扩展列表由登记表生成。
var desktopHello = control.HelloRequest{
	ClientName: "ada_chat",
	Extensions: helloExtensionNames(sideDesktop),
}
