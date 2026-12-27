package bot

// supervisor_contrib.go 是批 3 贡献面反向方法的协议适配：
// report.section（汇报段，turn-end 前提交）与 preamble.register/
// preamble.set（桌面 preamble 段声明+预提交文本）。身份从控制
// 会话绑定来（归属当前会话/轮次，插件选不了目标）；pluginId
// 虽由插件自报，但必须在该机器人进程已装载清单（caps）里且
// 有效启用，任意占用未装载 id 明示拒绝（checkAgentPluginLoaded，
// inbox.record 同口径）。汇报段渲染恒标来源、preamble 段带
// 来源头，报不出宿主判定段。参数严格
// 解码：多带判定字段（checks/conclusion 等）明示报错，不静默
// 忽略后让插件以为写进去了。校验/归集/限长在 app 层。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"ada_chat/internal/app"
)

// checkAgentPluginLoaded 核对 agent 侧自报 pluginId 真实装载:
// 必须在该机器人进程 initialize/刷新 hello 报告的已装载插件
// 清单(caps.Plugins/PluginDetails)里,且对该机器人有效启用。
// 无清单(对端没报告/旧运行时)一律拒绝并明示,不退回自报口径
// 让任意 id 占用来源标注与段归属。反向通道不传调用方插件
// 身份,同进程内已装载插件之间仍可互报——清单校验挡的是
// 未装载/已停用 id 的任意占用。
func (s *Supervisor) checkAgentPluginLoaded(r *instance, botID int, pluginID, method string) error {
	pluginID = strings.TrimSpace(pluginID)
	if pluginID == "" {
		return fmt.Errorf("%s: pluginId 不能为空（写插件自己的 id）", method)
	}
	if r.stopping.Load() {
		return fmt.Errorf("%s: 机器人进程已退出，未执行", method)
	}
	s.mu.Lock()
	caps := r.caps
	member := len(r.bots) == 0
	if _, ok := r.bots[botID]; ok {
		member = true
	}
	s.mu.Unlock()
	if !member {
		return fmt.Errorf("%s: 机器人 %d 已不在该进程成员里，未执行", method, botID)
	}
	if caps == nil {
		return fmt.Errorf("%s: 机器人进程未报告已装载插件清单，无法核对 pluginId %q，已拒绝（刷新插件清单或重启机器人进程后重试）", method, pluginID)
	}
	loaded := false
	for _, id := range caps.Plugins {
		if id == pluginID {
			loaded = true
			break
		}
	}
	if !loaded {
		for _, d := range caps.PluginDetails {
			if d.ID == pluginID {
				loaded = true
				break
			}
		}
	}
	if !loaded {
		return fmt.Errorf("%s: 插件 %s 不在该机器人已装载清单里，不能以它的名义调用", method, pluginID)
	}
	if bot := s.app.BotByID(botID); bot == nil {
		return fmt.Errorf("%s: 归属机器人 %d 不存在", method, botID)
	} else if !s.app.EffectivePluginEnabled(bot, pluginID) {
		return fmt.Errorf("%s: 插件 %s 对该机器人已停用，不能以它的名义调用", method, pluginID)
	}
	return nil
}

// decodeContribParams 严格解码贡献面参数：未知字段报错。
func decodeContribParams(params json.RawMessage, v any, method, shape string) error {
	dec := json.NewDecoder(bytes.NewReader(params))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s 参数非法:需要 %s（%v）", method, shape, err)
	}
	return nil
}

func (s *Supervisor) rpcReportSection(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string   `json:"sessionId"`
		PluginID  string   `json:"pluginId"`
		Title     string   `json:"title"`
		Lines     []string `json:"lines"`
	}
	if err := decodeContribParams(params, &p, "report.section", "{pluginId, title, lines}"); err != nil {
		return nil, err
	}
	if p.SessionID == "" {
		return nil, errors.New("report.section 需要 sessionId（由宿主按会话绑定注入，params 不要自带）")
	}
	bind, err := s.binding(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		out app.PluginReportResult
		op  error
	)
	if !s.app.OnUI(func() {
		if op = s.checkAgentPluginLoaded(r, bind.BotID, p.PluginID, "report.section"); op != nil {
			return
		}
		out, op = s.app.RecordPluginReportSection(app.PluginReportInput{
			PluginID: p.PluginID, Title: p.Title, Lines: p.Lines,
			SessionID: bind.SessionID, Turn: bind.Turn,
		})
	}) {
		return nil, errors.New("report.section: 界面线程未响应，汇报段未记录")
	}
	if op != nil {
		return nil, op
	}
	return out, nil
}

func (s *Supervisor) rpcPreambleRegister(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		PluginID  string `json:"pluginId"`
		Name      string `json:"name"`
		Band      string `json:"band"`
		Modes     string `json:"modes"`
		Order     int    `json:"order,omitempty"`
	}
	if err := decodeContribParams(params, &p, "preamble.register", "{pluginId, name, band, modes, order?}"); err != nil {
		return nil, err
	}
	if p.SessionID == "" {
		return nil, errors.New("preamble.register 需要 sessionId（由宿主按会话绑定注入，params 不要自带）")
	}
	bind, err := s.binding(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var op error
	if !s.app.OnUI(func() {
		if op = s.checkAgentPluginLoaded(r, bind.BotID, p.PluginID, "preamble.register"); op != nil {
			return
		}
		op = s.app.RegisterPluginPreambleSectionForBot(app.PluginPreambleDecl{
			PluginID: p.PluginID, Name: p.Name, Band: p.Band, Modes: p.Modes, Order: p.Order,
		}, bind.BotID)
	}) {
		return nil, errors.New("preamble.register: 界面线程未响应，段未注册")
	}
	if op != nil {
		return nil, op
	}
	return map[string]any{"registered": true, "name": p.Name}, nil
}

func (s *Supervisor) rpcPreambleSet(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		PluginID  string `json:"pluginId"`
		Name      string `json:"name"`
		Text      string `json:"text"`
	}
	if err := decodeContribParams(params, &p, "preamble.set", "{pluginId, name, text}"); err != nil {
		return nil, err
	}
	if p.SessionID == "" {
		return nil, errors.New("preamble.set 需要 sessionId（由宿主按会话绑定注入，params 不要自带）")
	}
	bind, err := s.binding(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	// agent 侧预提交只作用于绑定会话：一个机器人进程服务多条
	// 会话，文本不能串到别的会话/机器人。
	var op error
	if !s.app.OnUI(func() {
		if op = s.checkAgentPluginLoaded(r, bind.BotID, p.PluginID, "preamble.set"); op != nil {
			return
		}
		op = s.app.SetPluginPreambleTextForBot(p.PluginID, p.Name, bind.SessionID, bind.BotID, p.Text)
	}) {
		return nil, errors.New("preamble.set: 界面线程未响应，文本未提交")
	}
	if op != nil {
		return nil, op
	}
	return map[string]any{"set": true, "name": p.Name}, nil
}
