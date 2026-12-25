package controlrpc

// plugin.health 契约:聚合口径(最差状态/重载求和/最近错误)、拦截
// 不进 Invoker、未注入数据源明示未实现、参数非法明示报错。

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

func TestHealthFromSnapshotAggregates(t *testing.T) {
	rep := HealthFromSnapshot(HealthSnapshot{
		Fibers: []SnapshotFiber{
			{ID: "a#1", Plugin: "alpha", State: "active", Reloads: 2},
			{ID: "a#2", Plugin: "alpha", State: "failed", Error: "装配失败: 缺配置", Reloads: 1},
			{ID: "b#1", Plugin: "beta", State: "pending"},
			{ID: "c#1", Plugin: "gamma", State: "active", Error: "上次重载失败"},
		},
		Services: []SnapshotService{
			{Name: "tools", Provider: "alpha"},
			{Name: "llm", Provider: "alpha"},
			{Name: "orphan", Provider: ""},
		},
		Effects: []SnapshotEffect{{Plugin: "alpha"}, {Plugin: "alpha"}, {Plugin: "beta"}},
	})
	if len(rep.Plugins) != 3 {
		t.Fatalf("应聚合为 3 个插件: %+v", rep.Plugins)
	}
	alpha := rep.Plugins[0]
	if alpha.ID != "alpha" || alpha.State != "failed" || alpha.Fibers != 2 || alpha.Reloads != 3 {
		t.Fatalf("alpha 聚合不对(最差状态/实例数/重载求和): %+v", alpha)
	}
	if alpha.Error != "装配失败: 缺配置" || alpha.Effects != 2 {
		t.Fatalf("alpha 最近错误/副作用不对: %+v", alpha)
	}
	if len(alpha.Services) != 2 || alpha.Services[0] != "llm" || alpha.Services[1] != "tools" {
		t.Fatalf("alpha 服务应按名排序: %+v", alpha.Services)
	}
	if rep.Plugins[1].State != "pending" || rep.Plugins[2].Error != "上次重载失败" {
		t.Fatalf("beta/gamma 不对: %+v", rep.Plugins)
	}
	empty := HealthFromSnapshot(HealthSnapshot{})
	if empty.Plugins == nil || len(empty.Plugins) != 0 {
		t.Fatalf("空快照应返回非 nil 空数组: %+v", empty)
	}
}

// newHealthPair 起一对连接并返回 Server,便于 BindHealth。
func newHealthPair(t *testing.T, inv control.Invoker) (*Server, *Conn) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a, b := net.Pipe()
	srvConn := NewConn(ctx, a, a)
	cli := NewConn(ctx, b, b)
	t.Cleanup(func() { _ = srvConn.Close(); _ = cli.Close() })
	srv := NewServer(srvConn, inv)
	go func() { _ = srv.Serve() }()
	go func() { _ = cli.Serve() }()
	return srv, cli
}

func TestPluginHealthIntercepted(t *testing.T) {
	inv := &fakeInvoker{res: json.RawMessage(`{"ok":true}`)}
	srv, cli := newHealthPair(t, inv)
	srv.BindHealth(func() (control.PluginHealthReply, error) {
		return HealthFromSnapshot(HealthSnapshot{Fibers: []SnapshotFiber{
			{ID: "x#1", Plugin: "x", State: "active", Reloads: 1},
		}}), nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// 未握手先问健康必须被拒(不绕过 hello 的令牌认证)。
	if _, err := cli.Request(ctx, control.MethodPluginHealth, control.PluginHealthRequest{}); err == nil ||
		!seamerr.Is(err, seamerr.ErrAuth) {
		t.Fatalf("hello 前 plugin.health 应报 EAUTH: %v", err)
	}
	if _, err := cli.Request(ctx, control.MethodHello, control.HelloRequest{}); err != nil {
		t.Fatalf("hello 失败: %v", err)
	}
	inv.method = ""
	raw, err := cli.Request(ctx, control.MethodPluginHealth, control.PluginHealthRequest{})
	if err != nil {
		t.Fatalf("plugin.health 失败: %v", err)
	}
	var rep control.PluginHealthReply
	if err := json.Unmarshal(raw, &rep); err != nil || len(rep.Plugins) != 1 || rep.Plugins[0].Reloads != 1 {
		t.Fatalf("健康快照形状不对: %s err=%v", raw, err)
	}
	if inv.method != "" {
		t.Fatalf("plugin.health 不应进 Invoker,实际到达 %q", inv.method)
	}
}

func TestPluginHealthWithoutSourceIsUnimplemented(t *testing.T) {
	_, cli := newHealthPair(t, &fakeInvoker{res: json.RawMessage(`{}`)})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := cli.Request(ctx, control.MethodHello, control.HelloRequest{}); err != nil {
		t.Fatalf("hello 失败: %v", err)
	}
	_, err := cli.Request(ctx, control.MethodPluginHealth, map[string]any{})
	if err == nil || !seamerr.Is(err, seamerr.ErrUnimplemented) {
		t.Fatalf("未注入数据源应明示未实现: %v", err)
	}
}

func TestPluginHealthBadParamsAndSourceError(t *testing.T) {
	srv, cli := newHealthPair(t, &fakeInvoker{res: json.RawMessage(`{}`)})
	srv.BindHealth(func() (control.PluginHealthReply, error) {
		return control.PluginHealthReply{}, errors.New("快照读取失败")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := cli.Request(ctx, control.MethodHello, control.HelloRequest{}); err != nil {
		t.Fatalf("hello 失败: %v", err)
	}
	if _, err := cli.Request(ctx, control.MethodPluginHealth, json.RawMessage(`"不是对象"`)); err == nil {
		t.Fatal("参数形状非法应报错")
	}
	if _, err := cli.Request(ctx, control.MethodPluginHealth, map[string]any{}); err == nil {
		t.Fatal("数据源错误应透传报错,不给空清单")
	}
}
