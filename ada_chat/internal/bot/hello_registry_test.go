package bot

// hello 登记表门禁:声明与 handler 注册单源化后,三件事必须恒成立——
// 两侧声明列表与单源化前一致、登记表本身合法(声明必有 handler、
// 未声明注册必有理由)、实际注册的方法全集与登记一致。

import (
	"reflect"
	"sort"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// TestHelloExtensionNamesFromRegistry 守住行为不变:桌面声明顺序与
// 集合、网关声明集合与单源化前的手写列表一致(网关顺序改为登记序)。
func TestHelloExtensionNamesFromRegistry(t *testing.T) {
	desktop := helloExtensionNames(sideDesktop)
	wantDesktop := []string{"bot", "bot.task", "ask", "a2ui", "inbox", "report", "preamble", "bus", "memory", "skill", "terminal", "host.pty", "host.computer", "index"}
	if !reflect.DeepEqual(desktop, wantDesktop) {
		t.Fatalf("桌面 hello 扩展 = %v, want %v", desktop, wantDesktop)
	}
	if !reflect.DeepEqual(desktopHello.Extensions, wantDesktop) {
		t.Fatalf("desktopHello.Extensions = %v, want %v", desktopHello.Extensions, wantDesktop)
	}
	gateway := helloExtensionNames(sideGateway)
	sorted := append([]string(nil), gateway...)
	sort.Strings(sorted)
	if !reflect.DeepEqual(sorted, []string{"host.computer", "index", "memory"}) {
		t.Fatalf("网关 hello 扩展集合 = %v, want [host.computer index memory]", gateway)
	}
}

// TestValidateHelloRegistry 守住登记表本身合法。
func TestValidateHelloRegistry(t *testing.T) {
	if err := validateHelloRegistry(helloExtensions); err != nil {
		t.Fatalf("登记表不合法: %v", err)
	}
}

// TestValidateHelloRegistryRejects 守住门禁能抓三类漂移:声明了没
// handler、注册了没声明且没理由、方法跨条目重复。
func TestValidateHelloRegistryRejects(t *testing.T) {
	noopDesktop := func(s *Supervisor, r *instance, reg helloRegistrar) {}
	cases := map[string][]helloExtension{
		"声明没handler": {{
			Names: []string{"x"}, Declare: sideDesktop, Methods: []string{"x.a"},
		}},
		"注册没声明没理由": {{
			Names: []string{"x"}, Declare: sideDesktop, Methods: []string{"x.a"},
			registerDesktop: noopDesktop,
			registerGateway: func(g *rpcLinkGateway, reg helloRegistrar, botID int) {},
		}},
		"方法重复": {
			{Names: []string{"x"}, Declare: sideDesktop, Methods: []string{"x.a"}, registerDesktop: noopDesktop},
			{Names: []string{"y"}, Declare: sideDesktop, Methods: []string{"x.a"}, registerDesktop: noopDesktop},
		},
		"扩展名重复": {
			{Names: []string{"x"}, Declare: sideDesktop, Methods: []string{"x.a"}, registerDesktop: noopDesktop},
			{Names: []string{"x"}, Declare: sideDesktop, Methods: []string{"x.b"}, registerDesktop: noopDesktop},
		},
	}
	for name, reg := range cases {
		if err := validateHelloRegistry(reg); err == nil {
			t.Fatalf("%s: 应被门禁拒绝", name)
		}
	}
	// 有 ForwardNote 的未声明注册放行(网关 ask 转发就是这一形)。
	ok := []helloExtension{{
		Names: []string{"x"}, Declare: sideDesktop, Methods: []string{"x.a"},
		ForwardNote:     "网关转发",
		registerDesktop: noopDesktop,
		registerGateway: func(g *rpcLinkGateway, reg helloRegistrar, botID int) {},
	}}
	if err := validateHelloRegistry(ok); err != nil {
		t.Fatalf("有理由的未声明注册应放行: %v", err)
	}
}

// fakeEngine 记录 Handle 注册的方法名,供 bindRPC 核对;其余方法不用。
type fakeEngine struct {
	engine
	methods []string
}

func (f *fakeEngine) Handle(method string, h client.Handler) {
	f.methods = append(f.methods, method)
}
func (f *fakeEngine) OnUpdate(fn func(control.Update)) {}

// TestBindRPCRegistersRegistryMethods 守住桌面侧实际注册全集:除协议
// 核心 session.permission 外,全部落在登记表内且静态方法一个不少。
// 终端宿主未就绪时 host.pty.* / host.computer.* 整族不注册(既有
// 口径,动态族允许零个;网关侧不同,协议表兜底始终注册)。
func TestBindRPCRegistersRegistryMethods(t *testing.T) {
	s := &Supervisor{}
	r := &instance{rpc: &fakeEngine{}}
	// bindRPC 还注册 OnUpdate 与 session.permission;fakeEngine 的
	// OnUpdate 签名与 engine 接口不一致时这里会编译失败,提醒同步。
	s.bindRPC(r)
	fe := r.rpc.(*fakeEngine)
	var ext []string
	for _, m := range fe.methods {
		if m == "session.permission" {
			continue
		}
		ext = append(ext, m)
	}
	if err := checkRegisteredMethods(sideDesktop, ext); err != nil {
		t.Fatalf("桌面注册核对失败: %v(实际 %v)", err, ext)
	}
	// 静态方法抽查:bot/bot.task/bus/ask/memory/skill 都应在。
	seen := map[string]bool{}
	for _, m := range ext {
		seen[m] = true
	}
	for _, want := range []string{
		"bot.list", "bot.task.create", client.MethodAsk, "notify",
		"bus.drain", "memory.search", "skill.write",
	} {
		if !seen[want] {
			t.Fatalf("缺少注册方法 %s(实际 %v)", want, ext)
		}
	}
}

// TestRegisterHelloGatewayMethods 守住网关侧实际注册全集:ask 转发、
// memory 全集、host.computer.* 协议表、index.*,且不注册桌面专属扩展。
func TestRegisterHelloGatewayMethods(t *testing.T) {
	g := &rpcLinkGateway{s: &Supervisor{}}
	rec := &recordingRegistrar{}
	registerHelloGateway(g, rec, 7)
	if err := checkRegisteredMethods(sideGateway, rec.methods); err != nil {
		t.Fatalf("网关注册核对失败: %v(实际 %v)", err, rec.methods)
	}
	seen := map[string]bool{}
	for _, m := range rec.methods {
		seen[m] = true
	}
	// 网关 computer 有协议表兜底:宿主未就绪也注册 host.computer.*。
	for _, want := range []string{client.MethodAsk, "memory.search", "host.computer.screenshot", "index.search", "index.touch", "index.status"} {
		if !seen[want] {
			t.Fatalf("网关缺少注册方法 %s(实际 %v)", want, rec.methods)
		}
	}
	for _, banned := range []string{"bot.list", "bus.list", "skill.write", "notify"} {
		if seen[banned] {
			t.Fatalf("网关不应注册桌面专属方法 %s", banned)
		}
	}
}

// TestCheckRegisteredMethodsRejects 守住注册期核对能抓登记外方法与
// 登记了没注册到的静态方法。
func TestCheckRegisteredMethodsRejects(t *testing.T) {
	reg := []helloExtension{{
		Names: []string{"x"}, Declare: sideDesktop, Methods: []string{"x.a", "x.b"},
		registerDesktop: func(s *Supervisor, r *instance, reg helloRegistrar) {},
	}}
	if err := checkRegisteredMethodsIn(reg, sideDesktop, []string{"x.a", "x.b", "y.z"}); err == nil {
		t.Fatal("登记外方法应报错")
	}
	if err := checkRegisteredMethodsIn(reg, sideDesktop, []string{"x.a"}); err == nil {
		t.Fatal("静态方法缺注册应报错")
	}
	if err := checkRegisteredMethodsIn(reg, sideDesktop, []string{"x.a", "x.a", "x.b"}); err == nil {
		t.Fatal("重复注册应报错")
	}
}
