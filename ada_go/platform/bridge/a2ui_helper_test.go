package bridge_test

// a2ui-helper 是 TS 插件:a2ui_render 工具校验 surface 后经
// ada:host.invoke 走 a2ui.render 反向方法,等桌面回送 action。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	rpc "github.com/issueye/ada_go_v2/plugins/seam/host"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type fakeA2UIHost struct {
	caps    rpc.Capabilities
	outcome string
	method  string
	params  map[string]any
	calls   int
}

func (f *fakeA2UIHost) Capabilities() rpc.Capabilities { return f.caps }
func (f *fakeA2UIHost) ReadTextFile(context.Context, string, string, int, int) (string, error) {
	return "", nil
}
func (f *fakeA2UIHost) WriteTextFile(context.Context, string, string, string) error { return nil }

func (f *fakeA2UIHost) Invoke(_ context.Context, _ string, method string, params map[string]any, out any) error {
	f.calls++
	f.method, f.params = method, params
	payload := map[string]any{"outcome": f.outcome}
	if f.outcome == "action" {
		payload["action"] = map[string]any{
			"name": "submit", "sourceComponentId": "ok",
			"context": map[string]any{"from": "form"},
		}
		payload["dataModel"] = map[string]any{"form": map[string]any{"name": "小明"}}
	}
	raw, _ := json.Marshal(payload)
	return json.Unmarshal(raw, out)
}

func mountA2UIHelper(t *testing.T, fake *fakeA2UIHost) *seamtools.Registry {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountReadyOK(t, app, seamtools.Plugin(), nil)
	mountReadyOK(t, app, rpc.Plugin(), nil)
	reg := kernaltest.Service[*rpc.Registry](t, app, rpc.ServiceName)
	if _, err := reg.Set(fake); err != nil {
		t.Fatal(err)
	}
	manifest, err := plugin.Load("../../plugins/tool/a2ui-helper")
	if err != nil {
		t.Fatalf("读取 a2ui-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 a2ui-helper 失败: %v", err)
	}
	mountReadyOK(t, app, p, nil)
	return kernaltest.Service[*seamtools.Registry](t, app, "tools")
}

func callA2UI(t *testing.T, reg *seamtools.Registry, args map[string]any) seamtools.Result {
	t.Helper()
	raw, err := json.Marshal(args)
	kernaltest.NoErr(t, err)
	res, err := reg.Invoke(context.Background(), seamtools.CallInfo{Name: "a2ui_render", SessionID: "s1", Args: raw})
	if err != nil {
		t.Fatalf("a2ui_render 调用失败: %v", err)
	}
	return res
}

func a2uiText(res seamtools.Result) string {
	if len(res.Content) == 0 {
		return ""
	}
	return res.Content[0].Text
}

func validSurface() map[string]any {
	return map[string]any{
		"surfaceId": "signup", "title": "报名",
		"components": []any{
			map[string]any{"id": "root", "component": "Column", "children": []any{"name", "ok"}},
			map[string]any{"id": "name", "component": "TextField", "label": "姓名",
				"value":   map[string]any{"@path": "/form/name"},
				"@checks": []any{map[string]any{
					"condition": map[string]any{"@call": "required", "args": map[string]any{"value": map[string]any{"@path": "/form/name"}}},
					"message":   "姓名必填",
				}}},
			map[string]any{"id": "ok", "component": "Button", "text": "提交", "primary": true,
				"action": map[string]any{"name": "submit"}},
		},
		"dataModel": map[string]any{"form": map[string]any{"name": ""}},
	}
}

// TestTSA2UIHelperAction 守住正常路径:校验通过下发 a2ui.render,
// action 与 dataModel 快照回工具结果。
func TestTSA2UIHelperAction(t *testing.T) {
	fake := &fakeA2UIHost{caps: rpc.Capabilities{Extensions: []string{"a2ui"}}, outcome: "action"}
	reg := mountA2UIHelper(t, fake)
	res := callA2UI(t, reg, validSurface())
	if res.Status != seamtools.StatusOK || !strings.Contains(a2uiText(res), "用户动作: submit") ||
		!strings.Contains(a2uiText(res), "小明") {
		t.Fatalf("a2ui_render 结果不符: %+v %s", res, a2uiText(res))
	}
	if fake.method != "a2ui.render" || fake.params["surfaceId"] != "signup" {
		t.Fatalf("下发方法/参数不符: %s %+v", fake.method, fake.params)
	}
}

// TestTSA2UIHelperOutcomes 守住取消/超时明示,不伪造动作。
func TestTSA2UIHelperOutcomes(t *testing.T) {
	for outcome, want := range map[string]seamtools.Status{
		"cancelled": seamtools.StatusDenied,
		"timeout":   seamtools.StatusTimeout,
	} {
		fake := &fakeA2UIHost{caps: rpc.Capabilities{Extensions: []string{"a2ui"}}, outcome: outcome}
		reg := mountA2UIHelper(t, fake)
		res := callA2UI(t, reg, validSurface())
		if res.Status != want {
			t.Fatalf("outcome %s 应回 %s,实际 %+v %s", outcome, want, res, a2uiText(res))
		}
	}
	// 无 a2ui 扩展(无桌面宿主)明示拒绝,不下发。
	fake := &fakeA2UIHost{caps: rpc.Capabilities{}, outcome: "action"}
	reg := mountA2UIHelper(t, fake)
	res := callA2UI(t, reg, validSurface())
	if res.Status != seamtools.StatusDenied || fake.calls != 0 {
		t.Fatalf("无扩展应拒绝且不下发: %+v calls=%d", res, fake.calls)
	}
}

// TestTSA2UIHelperValidation 守住下发前校验:白名单/id/引用/函数/
// regex 安全子集任一不过都 fail 且不下发。
func TestTSA2UIHelperValidation(t *testing.T) {
	cases := map[string]func(map[string]any){
		"未支持组件": func(a map[string]any) {
			a["components"] = []any{
				map[string]any{"id": "root", "component": "Video", "url": "x"},
			}
		},
		"未知组件": func(a map[string]any) {
			a["components"] = []any{map[string]any{"id": "root", "component": "FancyChart"}}
		},
		"id重复": func(a map[string]any) {
			a["components"] = []any{
				map[string]any{"id": "root", "component": "Column"},
				map[string]any{"id": "root", "component": "Text", "text": "x"},
			}
		},
		"引用不存在": func(a map[string]any) {
			a["components"] = []any{
				map[string]any{"id": "root", "component": "Column", "children": []any{"ghost"}},
			}
		},
		"缺root": func(a map[string]any) {
			a["components"] = []any{map[string]any{"id": "only", "component": "Text", "text": "x"}}
		},
		"函数不在白名单": func(a map[string]any) {
			a["components"] = []any{
				map[string]any{"id": "root", "component": "Text",
					"text": map[string]any{"@call": "openUrl", "args": map[string]any{"url": "https://example.com"}}},
			}
		},
		"regex嵌套量词": func(a map[string]any) {
			a["components"] = []any{
				map[string]any{"id": "root", "component": "TextField",
					"@checks": []any{map[string]any{
						"condition": map[string]any{"@call": "regex", "args": map[string]any{"pattern": "(a+)+$", "value": "x"}},
						"message":   "格式不对",
					}}},
			}
		},
		"path穿越": func(a map[string]any) {
			a["components"] = []any{
				map[string]any{"id": "root", "component": "Text",
					"text": map[string]any{"@path": "/../secret"}},
			}
		},
	}
	for name, mutate := range cases {
		fake := &fakeA2UIHost{caps: rpc.Capabilities{Extensions: []string{"a2ui"}}, outcome: "action"}
		reg := mountA2UIHelper(t, fake)
		args := validSurface()
		mutate(args)
		res := callA2UI(t, reg, args)
		if res.Status == seamtools.StatusOK || fake.calls != 0 {
			t.Fatalf("%s 应校验拒绝且不下发: %+v %s calls=%d", name, res, a2uiText(res), fake.calls)
		}
		if a2uiText(res) == "" {
			t.Fatalf("%s 拒绝应带可操作原因", name)
		}
	}
}

// TestTSA2UIHelperModelForms 守住模型常见产出形态归一(真机截图):
// options 字符串数组/{text} 别名、CheckBox label 包装对象+checked
// 别名、标题与正文标题重复——下发前归一,不渲染 undefined/
// [object Object],标题只留弹窗那份。
func TestTSA2UIHelperModelForms(t *testing.T) {
	fake := &fakeA2UIHost{caps: rpc.Capabilities{Extensions: []string{"a2ui"}}, outcome: "action"}
	reg := mountA2UIHelper(t, fake)
	args := map[string]any{
		"surfaceId": "his-signup", "title": "HIS 需求/技术报名表单",
		"components": []any{
			map[string]any{"id": "root", "component": "Column", "children": []any{"head", "role", "dirs", "agree", "ok"}},
			map[string]any{"id": "head", "component": "Text", "variant": "h3", "text": "HIS 需求/技术报名表单"},
			map[string]any{"id": "role", "component": "ChoicePicker", "label": "您的身份角色",
				"options": []any{"医生", "护士", map[string]any{"text": "信息科", "value": "it"}},
				"value":   map[string]any{"@path": "/form/role"}},
			map[string]any{"id": "dirs", "component": "ChoicePicker", "label": map[string]any{"text": "关注的 HIS 方向（可多选）"},
				"choices": []any{map[string]any{"name": "电子病历"}, map[string]any{"label": "医保结算"}},
				"multiSelect": true,
				"value":       map[string]any{"@path": "/form/dirs"}},
			map[string]any{"id": "agree", "component": "Checkbox", "label": map[string]any{"text": "同意接收通知"},
				"checked": map[string]any{"@path": "/form/agree"}},
			map[string]any{"id": "ok", "component": "Button", "text": "提交报名",
				"action": map[string]any{"name": "submit"}},
		},
		"dataModel": map[string]any{"form": map[string]any{"role": "医生", "dirs": []any{}, "agree": true}},
	}
	res := callA2UI(t, reg, args)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("模型形态应归一通过: %+v %s", res, a2uiText(res))
	}
	raw, _ := json.Marshal(fake.params["components"])
	got := string(raw)
	for _, want := range []string{
		`"label":"医生","value":"医生"`, `"label":"信息科","value":"it"`,
		`"label":"电子病历","value":"电子病历"`, `"multiple":true`,
		`"component":"CheckBox"`, `"label":"同意接收通知"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("归一结果缺 %s: %s", want, got)
		}
	}
	if strings.Contains(got, `"id":"head"`) {
		t.Fatalf("与弹窗标题重复的正文标题应去掉: %s", got)
	}
	if fake.params["title"] != "HIS 需求/技术报名表单" {
		t.Fatalf("弹窗标题应保留: %+v", fake.params["title"])
	}
}

// TestTSA2UIHelperBadOptions 守住归一不了的选项给可操作错误且不下发。
func TestTSA2UIHelperBadOptions(t *testing.T) {
	for name, options := range map[string]any{
		"空对象选项": []any{map[string]any{}},
		"重复value": []any{
			map[string]any{"label": "甲", "value": "x"},
			map[string]any{"label": "乙", "value": "x"},
		},
		"空选项": []any{},
	} {
		fake := &fakeA2UIHost{caps: rpc.Capabilities{Extensions: []string{"a2ui"}}, outcome: "action"}
		reg := mountA2UIHelper(t, fake)
		args := validSurface()
		args["components"] = []any{
			map[string]any{"id": "root", "component": "Column", "children": []any{"pick"}},
			map[string]any{"id": "pick", "component": "ChoicePicker", "label": "选", "options": options,
				"value": map[string]any{"@path": "/form/pick"}},
		}
		res := callA2UI(t, reg, args)
		if res.Status == seamtools.StatusOK || fake.calls != 0 || !strings.Contains(a2uiText(res), "options") {
			t.Fatalf("%s 应拒绝带 options 原因且不下发: %+v %s calls=%d", name, res, a2uiText(res), fake.calls)
		}
	}
}

// TestTSA2UIHelperChart 守住 Chart 扩展组件:别名组件名、模型常见
// 数据形态归一成 {labels,series},@path 绑定原样下发。
func TestTSA2UIHelperChart(t *testing.T) {
	fake := &fakeA2UIHost{caps: rpc.Capabilities{Extensions: []string{"a2ui"}}, outcome: "action"}
	reg := mountA2UIHelper(t, fake)
	args := map[string]any{
		"surfaceId": "stats", "title": "统计",
		"components": []any{
			map[string]any{"id": "root", "component": "Column", "children": []any{"bar", "pie", "bound", "ok"}},
			map[string]any{"id": "bar", "component": "BarChart", "title": "月度报名",
				"data": []any{
					map[string]any{"label": "一月", "value": 12},
					map[string]any{"name": "二月", "value": "18"},
				}},
			map[string]any{"id": "pie", "component": "Chart", "variant": "doughnut",
				"data": map[string]any{"门诊": 30, "住院": 20}},
			map[string]any{"id": "bound", "component": "Chart", "chartType": "line",
				"data": map[string]any{"@path": "/stats/trend"}},
			map[string]any{"id": "ok", "component": "Button", "text": "知道了",
				"action": map[string]any{"name": "ack"}},
		},
		"dataModel": map[string]any{"stats": map[string]any{"trend": []any{1, 3, 2}}},
	}
	res := callA2UI(t, reg, args)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("Chart 应归一通过: %+v %s", res, a2uiText(res))
	}
	raw, _ := json.Marshal(fake.params["components"])
	got := string(raw)
	for _, want := range []string{
		`"component":"Chart"`, `"variant":"bar"`, `"variant":"donut"`, `"variant":"line"`,
		`"labels":["一月","二月"]`, `"values":[12,18]`,
		`"@path":"/stats/trend"`, `"showLegend":true`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("Chart 归一结果缺 %s: %s", want, got)
		}
	}
	// 多系列 {labels,datasets} 形态。
	fake2 := &fakeA2UIHost{caps: rpc.Capabilities{Extensions: []string{"a2ui"}}, outcome: "action"}
	reg2 := mountA2UIHelper(t, fake2)
	args["components"] = []any{
		map[string]any{"id": "root", "component": "Chart", "variant": "bar",
			"data": map[string]any{
				"labels": []any{"Q1", "Q2"},
				"datasets": []any{
					map[string]any{"label": "线上", "data": []any{5, 7}},
					map[string]any{"label": "线下", "data": []any{3}},
				},
			}},
	}
	if res := callA2UI(t, reg2, args); res.Status != seamtools.StatusOK {
		t.Fatalf("多系列 Chart 应通过: %+v %s", res, a2uiText(res))
	}
	raw, _ = json.Marshal(fake2.params["components"])
	if !strings.Contains(string(raw), `"name":"线上","values":[5,7]`) ||
		!strings.Contains(string(raw), `"name":"线下","values":[3,0]`) {
		t.Fatalf("多系列归一/补零不符: %s", raw)
	}
}

// TestTSA2UIHelperBadChart 守住坏图表拒绝:未知 variant、饼图负数/
// 全零、非数字、缺 data 都 fail 带可操作原因且不下发。
func TestTSA2UIHelperBadChart(t *testing.T) {
	cases := map[string]map[string]any{
		"未知variant": {"id": "root", "component": "Chart", "variant": "radar",
			"data": []any{1, 2}},
		"饼图负数": {"id": "root", "component": "PieChart",
			"data": []any{map[string]any{"label": "甲", "value": -1}}},
		"饼图全零": {"id": "root", "component": "Chart", "variant": "pie",
			"data": []any{0, 0}},
		"非数字": {"id": "root", "component": "Chart",
			"data": []any{map[string]any{"label": "甲", "value": "很多"}}},
		"缺data": {"id": "root", "component": "Chart", "variant": "bar"},
	}
	for name, comp := range cases {
		fake := &fakeA2UIHost{caps: rpc.Capabilities{Extensions: []string{"a2ui"}}, outcome: "action"}
		reg := mountA2UIHelper(t, fake)
		args := validSurface()
		args["components"] = []any{comp}
		res := callA2UI(t, reg, args)
		if res.Status == seamtools.StatusOK || fake.calls != 0 || a2uiText(res) == "" {
			t.Fatalf("%s 应拒绝带原因且不下发: %+v %s calls=%d", name, res, a2uiText(res), fake.calls)
		}
	}
}
