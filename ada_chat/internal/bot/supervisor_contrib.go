package bot

// supervisor_contrib.go 是批 3 贡献面反向方法的协议适配：
// report.section（汇报段，turn-end 前提交）与 preamble.register/
// preamble.set（桌面 preamble 段声明+预提交文本）。身份从控制
// 会话绑定来（归属当前会话/轮次，插件选不了目标）；pluginId
// 由插件自报并决定来源标注与段归属——反向通道不传调用方插件
// 身份（与 inbox.record/bus.publish 同口径），但汇报段渲染恒
// 标来源、preamble 段带来源头，报不出宿主判定段。参数严格
// 解码：多带判定字段（checks/conclusion 等）明示报错，不静默
// 忽略后让插件以为写进去了。校验/归集/限长在 app 层。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"ada_chat/internal/app"
)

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
	if _, err := s.binding(r, p.SessionID); err != nil {
		return nil, err
	}
	var op error
	if !s.app.OnUI(func() {
		op = s.app.RegisterPluginPreambleSection(app.PluginPreambleDecl{
			PluginID: p.PluginID, Name: p.Name, Band: p.Band, Modes: p.Modes, Order: p.Order,
		})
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
		op = s.app.SetPluginPreambleText(p.PluginID, p.Name, bind.SessionID, p.Text)
	}) {
		return nil, errors.New("preamble.set: 界面线程未响应，文本未提交")
	}
	if op != nil {
		return nil, op
	}
	return map[string]any{"set": true, "name": p.Name}, nil
}
