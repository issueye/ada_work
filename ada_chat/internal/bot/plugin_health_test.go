package bot

// 插件健康取数:无运行中实例明示空态错误(不拉起进程),网关按 botId
// 路由、缺 botId 明示报错。

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"ada_chat/internal/app"
)

func TestSupervisorPluginHealthNoProcess(t *testing.T) {
	s := &Supervisor{instances: map[string]*instance{}}
	if _, err := s.PluginHealth(1); !errors.Is(err, app.ErrNoRunningBotProcess) {
		t.Fatalf("无实例应返回 ErrNoRunningBotProcess: %v", err)
	}
	// 有实例但不含该机器人,同样是空态而不是借别人的进程。
	s.instances["k"] = &instance{bots: map[int]struct{}{2: {}}, rpc: &fakeEngine{}}
	if _, err := s.PluginHealth(1); !errors.Is(err, app.ErrNoRunningBotProcess) {
		t.Fatalf("机器人不在运行实例里应返回空态错误: %v", err)
	}
}

func TestGatewayPluginHealthRequiresBotID(t *testing.T) {
	g := &rpcLinkGateway{}
	if _, err := g.pluginHealth(context.Background(), json.RawMessage(`{}`)); err == nil {
		t.Fatal("缺 botId 应明示报错")
	}
	if _, err := g.pluginHealth(context.Background(), json.RawMessage(`{"botId":9}`)); err == nil {
		t.Fatal("机器人不在网关里应明示报错,不给空清单")
	}
	if _, err := g.pluginHealth(context.Background(), json.RawMessage(`"x"`)); err == nil {
		t.Fatal("参数形状非法应报错")
	}
}
