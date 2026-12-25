// Package watchpolicy 是单机器人监听的规则层(policy 插件):
// 观察工具结果,识别「只探索不写入 / plan 停滞 / 写后未验证」,
// 在下一次模型请求前注入纠正提示,并广播 watch/alert 供宿主展示。
//
// 与 agent-loop guard 的分工:guard 管错误连击与熔断(硬),本插件管
// 偏离与停滞(软提示);与宿主慢路 watch 的分工:本插件在 agent 进程内
// 秒级生效,宿主负责跨会话扫描、暂停请用户裁决与界面事件。
// 规则阈值全部走 preset 配置,不写死在宿主或内核。
package watchpolicy

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PolicyName 是插件 id。
const PolicyName = "watch-policy"

// EventAlert 是监听命中广播:宿主据此在机器人页显示事件(观察,不做门禁)。
const EventAlert = "watch/alert"

// Alert 是一次监听命中。
type Alert struct {
	SessionID string   `json:"sessionId,omitempty"`
	Reasons   []string `json:"reasons"`
	Level     string   `json:"level"` // hint / warning
	Text      string   `json:"text"`
}

// 原因码与宿主慢路共用词表。
const (
	ReasonExploreOnly     = "explore-only"
	ReasonPlanStale       = "plan-stale"
	ReasonWriteUnverified = "write-unverified"
)

type config struct {
	// ExploreThreshold 是连续只探索不写入的工具步数阈值;0 用默认 12,负数关闭该信号。
	// 命中 hint 后再探索 exploreWarningExtra 步未写入,升 warning 强制先 plan_set。
	ExploreThreshold int `json:"exploreThreshold,omitempty"`
	// PlanStaleSteps 是 plan 建立后多少步没更新算停滞;0 用默认 40,负数关闭。
	PlanStaleSteps int `json:"planStaleSteps,omitempty"`
}

func (c config) normalize() config {
	if c.ExploreThreshold == 0 {
		c.ExploreThreshold = 12
	}
	if c.PlanStaleSteps == 0 {
		c.PlanStaleSteps = 40
	}
	return c
}

// exploreWarningExtra 是 hint 后允许再探索的步数:超过仍未写入升 warning。
const exploreWarningExtra = 8

type sessionState struct {
	exploreSinceWrite int
	writes            int
	verified          bool
	planSeen          bool
	stepsSincePlan    int
	alertedExploreAt  int
	alertedPlanAt     int
	pending           *Alert
}

// tracker 是纯规则引擎:喂工具结果,产出待注入提示。无 I/O,可单测回放。
type tracker struct {
	conf     config
	mu       sync.Mutex
	sessions map[string]*sessionState
}

func newTracker(conf config) *tracker {
	return &tracker{conf: conf.normalize(), sessions: map[string]*sessionState{}}
}

var writeTools = map[string]bool{"write_file": true, "edit_file": true}

// progressTools 是不计探索的推进型工具:plan 同步、委派、后台等待。
var progressTools = map[string]bool{
	"plan_set": true, "plan_update": true, "subagent": true,
	"background_wait": true, "background_status": true, "background_list": true,
}

// verifyRe 识别验证型 shell 命令(构建/测试/检查)。
var verifyRe = regexp.MustCompile(`(?i)\b(go\s+(test|build|vet)|npm\s+(test|run)|yarn\s+(test|build)|pnpm\s+(test|run)|cargo\s+(test|build|check)|pytest|dotnet\s+(test|build)|mvn\s+(test|verify)|gradle\w*\s+(test|build|check)|make\s+(test|check|build)|tsc|eslint|gofmt|staticcheck)\b`)

// isVerifyShell 判断一次 shell 调用是不是验证动作:命令命中构建/测试
// 词表,或本轮已有写入后的 run_shell(在对改动做事)。
func isVerifyShell(call tools.CallInfo, writes int) bool {
	if call.Name != "run_shell" && call.Name != "background_run" {
		return false
	}
	if writes > 0 && call.Name == "run_shell" {
		return true
	}
	return verifyRe.Match(call.Args)
}

var planTools = map[string]bool{"plan_set": true, "plan_update": true}

// observe 记录一次工具结果;命中阈值时生成 pending 提示(下一次请求注入)。
func (t *tracker) observe(call tools.CallInfo, res tools.Result) *Alert {
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.sessions[call.SessionID]
	if st == nil {
		st = &sessionState{}
		t.sessions[call.SessionID] = st
	}
	ok := res.Status == tools.StatusOK || res.Status == ""
	st.stepsSincePlan++
	if planTools[call.Name] && ok {
		st.planSeen = true
		st.stepsSincePlan = 0
		st.alertedPlanAt = 0
	}
	if writeTools[call.Name] && ok {
		st.writes++
		st.verified = false
		st.exploreSinceWrite = 0
		st.alertedExploreAt = 0
	} else if progressTools[call.Name] || isVerifyShell(call, st.writes) {
		// 推进/验证不计探索:跑测试验证不是扫描,连跑多少步都不误报。
		// 与宿主慢路 bot_watch 同口径。
		if call.Name == "run_shell" || call.Name == "background_run" {
			st.verified = true
		}
	} else {
		st.exploreSinceWrite++
	}
	var reasons []string
	var lines []string
	level := "hint"
	if t.conf.ExploreThreshold > 0 && st.exploreSinceWrite >= t.conf.ExploreThreshold {
		// 第一档 hint 在阈值处;hint 后再探索 exploreWarningExtra 步升 warning,
		// 之后每 exploreWarningExtra 步重复 warning,直到写入重置。
		due := st.alertedExploreAt == 0 ||
			st.exploreSinceWrite >= st.alertedExploreAt+exploreWarningExtra
		if due {
			warning := st.alertedExploreAt > 0
			st.alertedExploreAt = st.exploreSinceWrite
			reasons = append(reasons, ReasonExploreOnly)
			if warning {
				level = "warning"
				lines = append(lines, fmt.Sprintf("【监听警告】已连续 %d 个工具步只探索未写入,提醒后仍未推进:立即先 plan_set 建计划(步骤带 acceptance),然后落盘第一版;确实被阻塞就明确说明阻塞,不要继续扫描。", st.exploreSinceWrite))
			} else {
				lines = append(lines, fmt.Sprintf("已连续 %d 个工具步只探索未写入:基于已有信息立即落盘第一版,或派 subagent 并行调研,或直接给出结论,不要继续扫描。", st.exploreSinceWrite))
			}
			if st.writes > 0 && !st.verified {
				reasons = append(reasons, ReasonWriteUnverified)
				lines = append(lines, "本轮已有写入但未验证:先跑构建/测试确认,再继续改。")
			}
		}
	}
	if t.conf.PlanStaleSteps > 0 && st.planSeen && st.stepsSincePlan >= t.conf.PlanStaleSteps &&
		st.stepsSincePlan >= st.alertedPlanAt+t.conf.PlanStaleSteps {
		st.alertedPlanAt = st.stepsSincePlan
		reasons = append(reasons, ReasonPlanStale)
		lines = append(lines, fmt.Sprintf("plan 已 %d 步未更新:用 plan_update 同步进度与验收证据,或说明为何偏离计划。", st.stepsSincePlan))
	}
	if len(reasons) == 0 {
		return nil
	}
	alert := &Alert{
		SessionID: call.SessionID,
		Reasons:   reasons,
		Level:     level,
		Text:      "【监听提醒】" + strings.Join(lines, ""),
	}
	st.pending = alert
	return alert
}

// takePending 取走某会话待注入提示(注入一次即清,不重复打扰)。
func (t *tracker) takePending(sessionID string) *Alert {
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.sessions[sessionID]
	if st == nil || st.pending == nil {
		return nil
	}
	alert := st.pending
	st.pending = nil
	return alert
}

// Plugin 返回 watch-policy 插件。
func Plugin() contract.Plugin {
	return contract.Func(PolicyName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		var conf config
		if err := cfg.Decode(&conf); err != nil {
			return nil, contract.Fail(contract.CodeInvalid, "watch-policy: 解析配置失败: %v", err)
		}
		tr := newTracker(conf)
		ctx.On(tools.EventResult, func(_ context.Context, _ contract.Context, args []any) (any, error) {
			if len(args) == 0 {
				return nil, nil
			}
			payload, ok := args[0].(map[string]any)
			if !ok {
				return nil, nil
			}
			call, _ := payload["call"].(tools.CallInfo)
			res, _ := payload["result"].(tools.Result)
			if alert := tr.observe(call, res); alert != nil {
				ctx.Emit(EventAlert, *alert)
				// 快路事件桥:同时经 control/update 上报宿主落盘展示,
				// 否则干预只注入模型、界面上看不到监听在陪跑。
				if data, err := json.Marshal(control.WatchAlert{
					Reasons: alert.Reasons, Level: alert.Level, Text: alert.Text,
				}); err == nil {
					ctx.Emit(control.EventUpdate, control.Update{
						SessionID: alert.SessionID, Kind: control.UpdateWatchAlert, Data: data,
					})
				}
			}
			return nil, nil
		})
		ctx.OnWaterfall(llm.EventRequest, func(_ context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
			if req, ok := input.(*llm.Request); ok && req != nil {
				if alert := tr.takePending(req.SessionID); alert != nil {
					req.Messages = append(req.Messages, llm.Message{
						Role:    llm.RoleSystem,
						Content: []llm.Block{{Kind: llm.BlockText, Text: alert.Text}},
					})
				}
			}
			return next(input)
		})
		return nil, nil
	})
}
