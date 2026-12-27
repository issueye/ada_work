package bot

// supervisor_inbox.go 是 inbox.record 反向方法的协议适配（批 2）：
// agent 侧插件把自己的里程碑报进后台任务收件箱。身份从控制会话
// 绑定来（归属当前机器人，插件选不了目标）；pluginId 由插件自报
// 并只决定 kind 命名空间——反向通道不传调用方插件身份（与
// bus.publish 自报 pluginId 同口径），但 kind 恒落成
// plugin:<pluginId>/<kind>，报不出宿主种类。非法输入明示报错
// （不学 notify 的静默丢弃），校验/去重/合并/静默在
// app.RecordPluginInbox。

import (
	"encoding/json"
	"errors"

	"ada_chat/internal/app"
)

func (s *Supervisor) rpcInboxRecord(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		PluginID  string `json:"pluginId"`
		Kind      string `json:"kind"`
		Key       string `json:"key,omitempty"`
		Title     string `json:"title"`
		Detail    string `json:"detail,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, errors.New("inbox.record 参数非法:需要 {pluginId, kind, key?, title, detail?}")
	}
	if p.SessionID == "" {
		return nil, errors.New("inbox.record 需要 sessionId（由宿主按会话绑定注入，params 不要自带）")
	}
	bind, err := s.binding(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		out app.PluginInboxResult
		op  error
	)
	if !s.app.OnUI(func() {
		if op = s.checkAgentPluginLoaded(r, bind.BotID, p.PluginID, "inbox.record"); op != nil {
			return
		}
		out, op = s.app.RecordPluginInbox(app.PluginInboxInput{
			PluginID: p.PluginID, Kind: p.Kind, Key: p.Key,
			Title: p.Title, Detail: p.Detail,
			BotID: bind.BotID, SessionID: bind.SessionID, Turn: bind.Turn,
		})
	}) {
		return nil, errors.New("inbox.record: 界面线程未响应，里程碑未记录")
	}
	if op != nil {
		return nil, op
	}
	return out, nil
}
