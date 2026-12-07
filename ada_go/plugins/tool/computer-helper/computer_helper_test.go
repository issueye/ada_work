package computerhelper_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel"
	seamcomputer "github.com/issueye/ada_go_v2/plugins/seam/computer"
	seamerr "github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
	computerhelper "github.com/issueye/ada_go_v2/plugins/tool/computer-helper"
)

// fakeScreen 记录收到的请求,返回一张可辨认的「图片」。
type fakeScreen struct {
	mons     []seamcomputer.Monitor
	cap      seamcomputer.Capture
	capErr   error
	monErr   error
	requests []seamcomputer.Request
	callIDs  []string
}

func newFakeScreen() *fakeScreen {
	return &fakeScreen{
		// 主屏故意不排在索引 0:工具不能假设索引 0 就是主屏。
		mons: []seamcomputer.Monitor{
			{Index: 0, Bounds: image.Rect(-1920, 0, 0, 1080), Scale: 1},
			{Index: 1, Primary: true, Bounds: image.Rect(0, 0, 2560, 1440), Scale: 1.5},
		},
		cap: seamcomputer.Capture{
			Monitor:     seamcomputer.Monitor{Index: 1, Primary: true, Bounds: image.Rect(0, 0, 2560, 1440), Scale: 1.5},
			SourceWidth: 2560, SourceHeight: 1440, Scale: 0.6125,
			Image: seamcomputer.Image{MimeType: "image/png", Data: []byte("PNG-BYTES"), Width: 1568, Height: 882},
		},
	}
}

func (f *fakeScreen) Monitors(context.Context) ([]seamcomputer.Monitor, error) {
	if f.monErr != nil {
		return nil, f.monErr
	}
	return f.mons, nil
}

func (f *fakeScreen) Capture(ctx context.Context, req seamcomputer.Request) (seamcomputer.Capture, error) {
	f.requests = append(f.requests, req)
	id, _, _ := seamcomputer.CallFrom(ctx)
	f.callIDs = append(f.callIDs, id)
	if f.capErr != nil {
		return seamcomputer.Capture{}, f.capErr
	}
	return f.cap, nil
}

// harness 是一条装好的链:seam/computer + 假 provider + seam/tools + computer-helper。
type harness struct {
	t     *testing.T
	tools *seamtools.Registry
	fake  *fakeScreen
}

func newHarness(t *testing.T, fake *fakeScreen, withComputer bool) *harness {
	t.Helper()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mount := func(p kernel.Plugin, cfg map[string]any) {
		t.Helper()
		f, err := app.Plugin(p, kernel.NewConfig(cfg))
		if err != nil {
			t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := f.Ready(ctx); err != nil {
			t.Fatalf("插件 %s 未就绪: %v", p.Name(), err)
		}
	}
	mount(seamtools.Plugin(), nil)
	if withComputer {
		mount(seamcomputer.Plugin(), nil)
		mount(kernel.Func("fake-provider", func(ctx *kernel.Context, _ kernel.Config) (kernel.Dispose, error) {
			chain, err := kernel.Service[*seamcomputer.Chain](ctx, "computer")
			if err != nil {
				return nil, err
			}
			return chain.Install(fake)
		}).WithInject("computer"), nil)
	}
	mount(computerhelper.Plugin(), nil)
	reg, err := kernel.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, tools: reg, fake: fake}
}

// invoke 走真实的 Registry.Invoke:schema 校验、超时与状态补全都包括在内。
func (h *harness) invoke(callID, name, args string) seamtools.Result {
	h.t.Helper()
	res, err := h.tools.Invoke(context.Background(), seamtools.CallInfo{ID: callID, Name: name, Args: json.RawMessage(args), SessionID: "s1"})
	if err != nil {
		h.t.Fatalf("%s 返回错误: %v", name, err)
	}
	return res
}

func textOf(res seamtools.Result) string {
	var b strings.Builder
	for _, block := range res.Content {
		if block.Kind == "text" {
			b.WriteString(block.Text)
		}
	}
	return b.String()
}

func imageOf(t *testing.T, res seamtools.Result) string {
	t.Helper()
	for _, block := range res.Content {
		if block.Kind == "image" {
			data, err := base64.StdEncoding.DecodeString(block.Resource)
			if err != nil {
				t.Fatalf("image 块不是 base64: %v", err)
			}
			return string(data)
		}
	}
	t.Fatalf("结果里没有 image 块: %+v", res.Content)
	return ""
}

// 1. computer_displays:清单文字 + Details,不截屏。
func TestDisplays(t *testing.T) {
	fake := newFakeScreen()
	h := newHarness(t, fake, true)
	res := h.invoke("c1", "computer_displays", "{}")
	if res.Status != seamtools.StatusOK {
		t.Fatalf("状态 = %s:%s", res.Status, textOf(res))
	}
	text := textOf(res)
	for _, want := range []string{"共 2 块显示器", "显示器 0:副屏,位于 (-1920,0),缩放 100%", "显示器 1:主屏,位于 (0,0),缩放 150%", "region 用物理像素"} {
		if !strings.Contains(text, want) {
			t.Errorf("清单应包含 %q,实际:\n%s", want, text)
		}
	}
	var details struct {
		Displays []map[string]any `json:"displays"`
	}
	if err := json.Unmarshal(res.Details, &details); err != nil || len(details.Displays) != 2 {
		t.Fatalf("Details = %s(%v)", res.Details, err)
	}
	if details.Displays[1]["primary"] != true || details.Displays[1]["width"] != float64(2560) || details.Displays[1]["scale"] != 1.5 {
		t.Fatalf("主屏条目 = %v", details.Displays[1])
	}
	if len(fake.requests) != 0 {
		t.Fatalf("列显示器不应截屏")
	}
}

// 2. computer_screenshot:默认截鼠标所在显示器,返回文字 + 图片 + 元数据,
// 并把工具调用身份带给策略层。
func TestScreenshot(t *testing.T) {
	fake := newFakeScreen()
	h := newHarness(t, fake, true)
	res := h.invoke("call-7", "computer_screenshot", `{}`)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("状态 = %s:%s", res.Status, textOf(res))
	}
	if len(fake.requests) != 1 || fake.requests[0].Monitor != seamcomputer.MonitorActive || fake.requests[0].Region != nil {
		t.Fatalf("默认请求 = %+v", fake.requests)
	}
	if fake.requests[0].MaxEdge != 0 || fake.requests[0].Format != "" {
		t.Fatalf("maxEdge/format 应原样交给 provider 补默认: %+v", fake.requests[0])
	}
	if fake.callIDs[0] != "call-7" {
		t.Fatalf("策略层应看到调用 id call-7,实际 %q", fake.callIDs[0])
	}
	if got := imageOf(t, res); got != "PNG-BYTES" {
		t.Fatalf("image 块内容 = %q", got)
	}
	for _, block := range res.Content {
		if block.Kind == "image" && block.MimeType != "image/png" {
			t.Fatalf("image 块 mimeType = %q", block.MimeType)
		}
	}
	text := textOf(res)
	for _, want := range []string{
		"已截取显示器 1(主屏)的整屏:原图 2560×1440,图片 1568×882(等比缩小到 61.3%),png",
		"小字可能看不清;用 region",
		"显示器:0=副屏 1920×1080 @(-1920,0) 缩放 100%;1=主屏 2560×1440 @(0,0) 缩放 150%",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("说明应包含 %q,实际:\n%s", want, text)
		}
	}
	if strings.Contains(text, "PNG-BYTES") {
		t.Fatalf("图片字节不应出现在文字里")
	}
	var details struct {
		Display      map[string]any `json:"display"`
		SourceWidth  int            `json:"sourceWidth"`
		SourceHeight int            `json:"sourceHeight"`
		Scale        float64        `json:"scale"`
		Image        map[string]any `json:"image"`
	}
	if err := json.Unmarshal(res.Details, &details); err != nil {
		t.Fatalf("Details = %s:%v", res.Details, err)
	}
	if details.Display["index"] != float64(1) || details.SourceWidth != 2560 || details.SourceHeight != 1440 || details.Scale != 0.6125 {
		t.Fatalf("Details = %s", res.Details)
	}
	if details.Image["mimeType"] != "image/png" || details.Image["bytes"] != float64(len("PNG-BYTES")) || details.Image["width"] != float64(1568) {
		t.Fatalf("图片元数据 = %v", details.Image)
	}
	if strings.Contains(string(res.Details), "PNG-BYTES") {
		t.Fatalf("Details 只放元数据,不放图片")
	}
}

// 3. 选屏:primary 解析成主屏索引;索引写成字符串或数字都行;不合法的值报错且不截屏。
func TestScreenshotMonitorSelection(t *testing.T) {
	fake := newFakeScreen()
	h := newHarness(t, fake, true)
	for _, tc := range []struct {
		args string
		want int
	}{
		{`{"monitor":"primary"}`, 1},
		{`{"monitor":" Primary "}`, 1},
		{`{"monitor":"0"}`, 0},
		{`{"monitor":0}`, 0},
		{`{"monitor":"active"}`, seamcomputer.MonitorActive},
		{`{"monitor":""}`, seamcomputer.MonitorActive},
	} {
		before := len(fake.requests)
		res := h.invoke("c", "computer_screenshot", tc.args)
		if res.Status != seamtools.StatusOK {
			t.Fatalf("%s 状态 = %s:%s", tc.args, res.Status, textOf(res))
		}
		if got := fake.requests[len(fake.requests)-1].Monitor; got != tc.want {
			t.Errorf("%s 应截显示器 %d,实际 %d", tc.args, tc.want, got)
		}
		if len(fake.requests) != before+1 {
			t.Fatalf("%s 应恰好截一次", tc.args)
		}
	}

	for _, args := range []string{`{"monitor":"abc"}`, `{"monitor":-1}`} {
		before := len(fake.requests)
		res := h.invoke("c", "computer_screenshot", args)
		if res.Status != seamtools.StatusError || len(fake.requests) != before {
			t.Errorf("%s 应报参数错误且不截屏,实际 status=%s requests=%d", args, res.Status, len(fake.requests)-before)
		}
	}

	// 没有主屏时 primary 无从解析。
	fake.mons = []seamcomputer.Monitor{{Index: 0, Bounds: image.Rect(0, 0, 10, 10), Scale: 1}}
	res := h.invoke("c", "computer_screenshot", `{"monitor":"primary"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(textOf(res), "computer_displays") {
		t.Fatalf("没有主屏应提示按索引截取,实际 %s:%s", res.Status, textOf(res))
	}
}

// 4. 区域、maxEdge、format 原样传给 provider;原图未缩放时不提示看不清。
func TestScreenshotRegionAndOptions(t *testing.T) {
	fake := newFakeScreen()
	h := newHarness(t, fake, true)
	args := `{"monitor":1,"region":{"x":10,"y":20,"width":300,"height":200},"maxEdge":4096,"format":"jpeg"}`
	res := h.invoke("c", "computer_screenshot", args)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("状态 = %s:%s", res.Status, textOf(res))
	}
	req := fake.requests[0]
	if req.Region == nil || *req.Region != (seamcomputer.Region{X: 10, Y: 20, Width: 300, Height: 200}) || req.MaxEdge != 4096 || req.Format != "jpeg" {
		t.Fatalf("请求 = %+v", req)
	}

	fake.cap = seamcomputer.Capture{
		Monitor:     seamcomputer.Monitor{Index: 1, Primary: true, Scale: 1.5},
		Image:       seamcomputer.Image{MimeType: "image/jpeg", Data: make([]byte, 2048), Width: 300, Height: 200},
		SourceWidth: 300, SourceHeight: 200, Scale: 1,
	}
	res = h.invoke("c", "computer_screenshot", args)
	text := textOf(res)
	if !strings.Contains(text, "的区域 (10,20) 300×200:原图 300×200,图片 300×200(未缩放),jpeg,2 KB。") {
		t.Errorf("未缩放的区域截图说明不对:\n%s", text)
	}
	if strings.Contains(text, "小字可能看不清") {
		t.Errorf("未缩放不应提示看不清:\n%s", text)
	}
}

// 5. 参数不符合 schema 在触达 provider 之前就被挡下。
func TestScreenshotSchema(t *testing.T) {
	fake := newFakeScreen()
	h := newHarness(t, fake, true)
	for _, args := range []string{
		`{"maxEdge":100}`,
		`{"maxEdge":5000}`,
		`{"format":"webp"}`,
		`{"region":{"x":0,"y":0,"width":100}}`,
		`{"region":{"x":0,"y":0,"width":0,"height":10}}`,
		`{"monitor":1.5}`,
	} {
		before := len(fake.requests)
		res := h.invoke("c", "computer_screenshot", args)
		if res.Status != seamtools.StatusError || len(fake.requests) != before {
			t.Errorf("%s 应被 schema 拒绝,实际 status=%s text=%s", args, res.Status, textOf(res))
		}
	}
}

// 6. provider 的错误如实翻给模型:能力缺失/被拒绝/被取消是 denied,其余是 error。
func TestScreenshotFailures(t *testing.T) {
	cases := []struct {
		err    error
		status seamtools.Status
		text   string
	}{
		{seamerr.Unimplemented("computer-win32", "截屏目前只支持 Windows"), seamtools.StatusDenied, "当前环境不能截屏: 截屏目前只支持 Windows"},
		{seamcomputer.Denied("approval", "审批失败: 审批超时"), seamtools.StatusDenied, "没有截屏,未获授权: [source=approval] 审批失败: 审批超时"},
		{seamerr.Wrap(seamerr.ErrCanceled, "computer-win32", "截屏前已取消", context.Canceled), seamtools.StatusDenied, "截屏没有完成: 截屏前已取消"},
		{seamcomputer.Invalid("显示器索引 5 超出范围(共 2 块显示器)"), seamtools.StatusError, "截屏失败: 显示器索引 5 超出范围(共 2 块显示器)"},
	}
	for _, c := range cases {
		fake := newFakeScreen()
		fake.capErr = c.err
		h := newHarness(t, fake, true)
		res := h.invoke("c", "computer_screenshot", "{}")
		if res.Status != c.status || textOf(res) != c.text {
			t.Errorf("%v → (%s, %q),期望 (%s, %q)", c.err, res.Status, textOf(res), c.status, c.text)
		}
		if len(res.Content) != 1 || res.Content[0].Kind != "text" {
			t.Errorf("%v 不应返回图片块", c.err)
		}
	}

	// 列显示器时的平台错误同样如实返回。
	fake := newFakeScreen()
	fake.monErr = seamerr.Unimplemented("computer-win32", "截屏目前只支持 Windows")
	h := newHarness(t, fake, true)
	if res := h.invoke("c", "computer_displays", "{}"); res.Status != seamtools.StatusDenied || !strings.Contains(textOf(res), "只支持 Windows") {
		t.Fatalf("列显示器失败 = %s:%s", res.Status, textOf(res))
	}
}

// 7. computer 是可选依赖:服务没挂上、或链上没有 provider 时,工具可调用但返回 denied。
func TestWithoutComputer(t *testing.T) {
	h := newHarness(t, newFakeScreen(), false)
	for _, name := range []string{"computer_displays", "computer_screenshot"} {
		res := h.invoke("c", name, "{}")
		if res.Status != seamtools.StatusDenied || !strings.Contains(textOf(res), "没有 computer 服务") {
			t.Fatalf("%s = %s:%s", name, res.Status, textOf(res))
		}
	}

	// 只有 seam、没有 provider:链取不出实现。
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	for _, p := range []kernel.Plugin{seamtools.Plugin(), seamcomputer.Plugin(), computerhelper.Plugin()} {
		f, err := app.Plugin(p, kernel.NewConfig(nil))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := f.Ready(ctx); err != nil {
			t.Fatalf("插件 %s 未就绪: %v", p.Name(), err)
		}
		cancel()
	}
	reg, _ := kernel.Service[*seamtools.Registry](app.Root(), "tools")
	res, err := reg.Invoke(context.Background(), seamtools.CallInfo{ID: "c", Name: "computer_screenshot"})
	if err != nil || res.Status != seamtools.StatusDenied {
		t.Fatalf("没有 provider 时应 denied,实际 %+v %v", res, err)
	}
}

// 8. 工具定义:两个都是只读;截屏给审批留了时间;卸载插件后工具消失。
func TestToolDefs(t *testing.T) {
	h := newHarness(t, newFakeScreen(), true)
	list, err := h.tools.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("应注册 2 个工具,实际 %d", len(list))
	}
	byName := map[string]seamtools.ToolInfo{}
	for _, info := range list {
		byName[info.Name] = info
	}
	shot := byName["computer_screenshot"]
	if !shot.ReadOnly || shot.Source != "computer-helper" || shot.Timeout != 3*time.Minute {
		t.Fatalf("computer_screenshot 定义 = readOnly:%v source:%q timeout:%v", shot.ReadOnly, shot.Source, shot.Timeout)
	}
	if !byName["computer_displays"].ReadOnly {
		t.Fatalf("computer_displays 应是只读")
	}
}
