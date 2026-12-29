// Package tooldiscipline 是工具纪律 policy 插件（下沉批A3）：原桌面
// 角色模板烘焙进机器人 Instruction 的工具纪律段（行为契约）改由
// agent 层按模式分流注入，模板升级即全员生效，不再靠新建机器人
// 烘焙 + 旧机器人手动同步。
//
// 定位约束：
//   - 只软注入文本，不停轮、不拒绝工具、不改权限/审批边界；
//   - 与 robot-dispatch 纪律去重：机器人主轮的「只管派发/派发失败
//     不下场/工具面展开」只在 dispatch 纪律里说，本插件机器人变体
//     不再重复（原纪律 4.1/4.2 整删）；dispatch 缺失时降级明示
//     失去派发纪律，本插件仍带档案选择与通用条目；
//   - 缓存口径选边 system 头部：纪律会话内稳定（模式创建时定性
//     固定、子代理档案固定），插在第一条 system 之后进前缀缓存
//     （与 insertSystemSection 同位），每步请求同字节不废缓存；
//     请求尾部只留易变段（派发纪律/软提醒/召回）。变体按会话
//     冻结：首次判定后本会话不再变，模式判定抖动不改头部；
//   - 存量机器人 Instruction 里的旧纪律段（标题行标记）在注入前
//     从 system 消息剥离再注入现行版，不双份、旧版自动更新；
//     段外用户自写内容原样保留。剥离只动当次请求组装，不写
//     session、不改落盘 Instruction（用户编辑页看到的原文不变，
//     只是模型侧以插件现行版为准）。
package tooldiscipline

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// PolicyName 是插件 id。
const PolicyName = "tool-discipline"

// llm/request 优先级见 seam/llm 登记表 PriorityToolDiscipline。

// disciplineMarkers 是纪律段标题行：现行版与旧版（带监听表述）
// 都认，存量 Instruction 里的旧段靠它定位剥离。
var disciplineMarkers = []string{"工具纪律(行为契约):", "工具纪律(行为契约,监听会按此核对):"}

// variant 是按模式分流的纪律变体。
type variant int

const (
	variantAgentMain   variant = iota // AGENT 主轮/编排任务会话/未知
	variantRobotMain                  // 机器人模式主轮
	variantSubExecute                 // 可写执行子代理
	variantSubReadonly                // 只读子代理（探索/审查/调查/未知档案）
)

// 纪律条目：与原宿主 toolDiscipline 同源去重后的条目池，变体
// 按模式拼装并重新编号。机器人主轮专属的派发口径（原 4.1/4.2）
// 不在此重复——robot-dispatch 纪律已覆盖（去重）。
const (
	itemPlan              = "先 plan 后探索:多步骤任务第一步用 plan_set 建计划,每步写 acceptance(怎么算完成);完成时 plan_update 带 evidence(命令与结果/文件清单)。探索前先 plan_set,不要等探索完才补;方向变化时先 plan_update 同步当前步与证据再继续。"
	itemParams            = "参数名以工具 schema 为准:edit_file 是 path/old/new(不是 old_string/new_string),换行直接用 LF(CRLF 文件宿主自动归一,不要写 \\r\\n 字面转义);read_file 按行读(startLine/endLine/limit 都是行数,一次读够目标段);报错说缺字段时先对照错误里的参数表改名,不要原样重试。"
	itemFailStrategy      = "连续失败换策略:同一工具连错 2 次就停下来换方法(先读文件/查 schema/整文件重写/换工具);相同调用不要原样重复;工具错误结果附的换策略提示照着换。"
	itemDispatchArchives  = "探索超阈值派 subagent:大范围只读探索、独立审查、多个互不依赖的调查,用 subagent 工具委派(explore=只读探索,review=独立审查,execute=可写执行[克隆/改文件/生成产物/跑验证],investigate=查工作区外依赖源码/module cache,只读 shell;executor/planner 是 role 模型分工不是档案名,写任务 agent 填 execute),prompt 写清目标/范围/验收;不要把几十次只读调用堆在自己上下文里。探索步数明显膨胀时立刻派,不要继续自己探索。"
	itemVerify            = "完成前验证:有写入必须跑构建/测试并把结果写进 evidence;plan 没全完成、验收步没证据、写后未验证时不要宣称完成,汇报里明示未完成项。"
	itemValidationRobot   = "验证分级:先跑目标包/受影响包的构建与测试,再考虑全量;全量或预期超过一分钟的命令用 background_run 后台跑,不要前台反复重试。机器人主轮不要 background_wait 等长验证(单次封顶 20 秒)——已派发的验证由子代理跑,主轮短任务的长验证后台跑后先汇报结论并明示验证未完成、结束本轮释放会话。后台验证结果未回前契约验证只能标未完成,不要以「进行中」收尾汇报,结果回送后 plan_update 回写 evidence 并补报;-count=1 慎用(绕过缓存让全量更慢);管道(如 | Select-Object)会掩盖退出码,判成败要看输出里的 FAIL 而不是工具状态;每完成一步及时 plan_update,不要攒到最后。"
	itemValidationAgent   = "验证分级:先跑目标包/受影响包的构建与测试,再考虑全量;全量或预期超过一分钟的命令用 background_run 后台跑,不要前台反复重试,可 background_wait 等结果。后台验证结果未回前只能标未完成,不要以「进行中」收尾汇报,结果回送后 plan_update 回写 evidence 并补报;-count=1 慎用(绕过缓存让全量更慢);管道(如 | Select-Object)会掩盖退出码,判成败要看输出里的 FAIL 而不是工具状态;每完成一步及时 plan_update,不要攒到最后。"
	itemSoulMemory        = "人格与记忆分开:名字、性格、语气、价值观属于 SOUL.md(家目录根文件,用户在机器人对话框灵魂页改);memory_write 只记事实、偏好与决定,不要把「我叫什么/我是什么性格」写进记忆。"
	itemBugMethod         = "bug 定位方法论(定位类任务):先复现再解释——能复现的先写最小复现/失败测试,不能复现的先加日志或诊断输出拿到证据,不凭可疑代码行直接改;动手翻代码前先列假设清单(每个假设写清怎么证伪:看哪份日志/跑哪条命令/读哪段代码),按可能性逐个排除,排除一个就在 plan 里记一个;翻框架/依赖源码(module cache 等工作区外考古)限 10 步,超限就派 investigate 子代理接力或 ask_user 明示卡点,不要自己无限翻;每排除一个假设、每拿到一份关键证据就及时 plan_update,不要攒到定位完才同步。"
	itemEvidenceReport    = "回报带证据:结论附文件位置/命令与结果等可核查依据,区分事实、推断与未知;没查到的明说未验证,不编造。只做交办范围内的事,不越界改动。"
	itemBugMethodReadonly = "bug 定位方法论(定位类任务):先复现或拿到日志/诊断证据再解释,不凭可疑代码行直接下结论;动手翻代码前先列假设清单(每个假设写清怎么证伪:看哪份日志/跑哪条命令/读哪段代码),按可能性逐个排除并记录;翻框架/依赖源码(module cache 等工作区外考古)限 10 步,超限就回报父代理明示卡点,不要自己无限翻。"
)

// disciplineText 按变体拼纪律全文（标题行与旧段标记一致）。
func disciplineText(v variant) string {
	var items []string
	switch v {
	case variantRobotMain:
		items = []string{itemPlan, itemParams, itemFailStrategy, itemDispatchArchives,
			itemVerify, itemValidationRobot, itemSoulMemory, itemBugMethod}
	case variantSubExecute:
		items = []string{itemPlan, itemParams, itemFailStrategy,
			itemVerify, itemValidationAgent, itemBugMethod}
	case variantSubReadonly:
		items = []string{itemParams, itemFailStrategy, itemEvidenceReport, itemBugMethodReadonly}
	default: // variantAgentMain
		items = []string{itemPlan, itemParams, itemFailStrategy, itemDispatchArchives,
			itemVerify, itemValidationAgent, itemSoulMemory, itemBugMethod}
	}
	var b strings.Builder
	b.WriteString(disciplineMarkers[0])
	for i, item := range items {
		b.WriteString("\n")
		b.WriteString(itoa(i + 1))
		b.WriteString(". ")
		b.WriteString(item)
	}
	return b.String()
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}

// stripDisciplineBlock 从一段文本剥离旧纪律段（标题行起到段后
// 第一个空行或文末，与原宿主 disciplineBlockSpan 同口径）；
// 无旧段原样返回。段外内容保留，剥离后收尾空白归一。
func stripDisciplineBlock(text string) string {
	for {
		idx := -1
		for _, marker := range disciplineMarkers {
			if at := strings.Index(text, marker); at >= 0 && (idx < 0 || at < idx) {
				idx = at
			}
		}
		if idx < 0 {
			return text
		}
		end := len(text)
		if blank := strings.Index(text[idx:], "\n\n"); blank >= 0 {
			end = idx + blank
		}
		text = text[:idx] + text[end:]
	}
}

// injectDiscipline 把纪律注入请求头部：先剥离各 system 消息里
// 的旧纪律段（存量双注入处理），再把现行版插在第一条 system
// 之后（无 system 时插到最前）。同请求重复调用幂等：已注入的
// 现行版先被剥离再原位重插，字节不变。
func injectDiscipline(req *llm.Request, text string) {
	if req == nil || text == "" {
		return
	}
	msgs := req.Messages[:0]
	for _, m := range req.Messages {
		if m.Role == llm.RoleSystem {
			blocks := m.Content[:0]
			for _, b := range m.Content {
				if b.Kind == llm.BlockText {
					b.Text = strings.TrimRight(stripDisciplineBlock(b.Text), " \t\r\n")
					if strings.TrimSpace(b.Text) == "" {
						continue
					}
				}
				blocks = append(blocks, b)
			}
			m.Content = blocks
			if len(m.Content) == 0 {
				continue
			}
		}
		msgs = append(msgs, m)
	}
	req.Messages = msgs
	at := 0
	if len(req.Messages) > 0 && req.Messages[0].Role == llm.RoleSystem {
		at = 1
	}
	section := llm.Message{
		Role:    llm.RoleSystem,
		Content: []llm.Block{{Kind: llm.BlockText, Text: text}},
	}
	req.Messages = append(req.Messages, llm.Message{})
	copy(req.Messages[at+1:], req.Messages[at:])
	req.Messages[at] = section
}

// variantOf 按会话 Meta 判定变体；Meta 未声明时查 control
// session.list 的 execMode/kind（与 robot-dispatch 同口径），
// 查不到按 AGENT 主轮通用变体（纪律本就全模式适用，未知不
// 静默缺席；机器人专属口径由 dispatch 纪律另行覆盖）。
func variantOf(ctx context.Context, c contract.Context, sessionID string) variant {
	if sess, ok := session.FromContext(ctx); ok && sess != nil && sess.ID() == sessionID {
		meta := sess.Meta()
		if meta.Agent != "" || meta.Parent != "" || meta.Depth > 0 {
			if strings.EqualFold(strings.TrimSpace(meta.Agent), "execute") {
				return variantSubExecute
			}
			return variantSubReadonly
		}
		if control.NormalizeKind(meta.Kind) == control.SessionKindTask {
			return variantAgentMain
		}
		switch control.NormalizeExecMode(meta.ExecMode) {
		case control.ExecModeRobot:
			return variantRobotMain
		case control.ExecModeAgent:
			return variantAgentMain
		}
	}
	if v, ok := c.TryService("control"); ok {
		if inv, ok := v.(control.Invoker); ok && inv != nil {
			if raw, err := inv.Invoke(ctx, control.MethodSessionList, nil); err == nil && len(raw) > 0 {
				var list []control.SessionInfo
				if json.Unmarshal(raw, &list) == nil {
					for _, info := range list {
						if info.ID != sessionID {
							continue
						}
						if control.NormalizeKind(info.Kind) != control.SessionKindTask &&
							control.NormalizeExecMode(info.ExecMode) == control.ExecModeRobot {
							return variantRobotMain
						}
						return variantAgentMain
					}
				}
			}
		}
	}
	return variantAgentMain
}

type config struct {
	// Inject 是否注入工具纪律：nil（未配置）默认开启。关闭后
	// 旧纪律段也不剥离（存量 Instruction 原样进模型）。
	Inject *bool `json:"inject,omitempty"`
}

const maxFrozenSessions = 1024

// Plugin 返回 tool-discipline 插件：llm/request 头部注入按模式
// 分流的工具纪律，变体按会话冻结保前缀缓存。
func Plugin() contract.Plugin {
	return contract.Func(PolicyName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		var raw config
		if err := cfg.Decode(&raw); err != nil {
			return nil, contract.Fail(contract.CodeInvalid, "tool-discipline: 解析配置失败: %v", err)
		}
		if raw.Inject != nil && !*raw.Inject {
			return nil, nil
		}
		var mu sync.Mutex
		frozen := map[string]variant{}
		var order []string
		ctx.OnWaterfall(llm.EventRequest, func(reqCtx context.Context, c contract.Context, input any, next contract.Next) (any, error) {
			req, ok := input.(*llm.Request)
			if !ok || req == nil {
				return next(input)
			}
			v := variantAgentMain
			if req.SessionID != "" {
				mu.Lock()
				if got, ok := frozen[req.SessionID]; ok {
					v = got
					mu.Unlock()
				} else {
					mu.Unlock()
					v = variantOf(reqCtx, c, req.SessionID)
					mu.Lock()
					if _, ok := frozen[req.SessionID]; !ok {
						frozen[req.SessionID] = v
						order = append(order, req.SessionID)
						for len(order) > maxFrozenSessions {
							delete(frozen, order[0])
							order = order[1:]
						}
					} else {
						v = frozen[req.SessionID]
					}
					mu.Unlock()
				}
			} else {
				v = variantOf(reqCtx, c, req.SessionID)
			}
			injectDiscipline(req, disciplineText(v))
			return next(input)
		}, contract.WithPriority(llm.PriorityToolDiscipline))
		return nil, nil
	}).WithOptional("control")
}
