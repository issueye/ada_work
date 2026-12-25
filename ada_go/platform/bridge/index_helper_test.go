package bridge_test

// index-helper 已迁到 TS:search_code 经 ada:host.invoke 调宿主 index.search。
// 这里从清单装载 TS 源码,验证命中格式化、新鲜度尾行与不可用回退提示。

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	rpc "github.com/issueye/ada_go_v2/plugins/seam/host"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type fakeIndexHost struct {
	result  map[string]any
	err     error
	method  string
	session string
	params  map[string]any
}

func (f *fakeIndexHost) Capabilities() rpc.Capabilities {
	return rpc.Capabilities{Extensions: []string{"index"}}
}
func (f *fakeIndexHost) ReadTextFile(context.Context, string, string, int, int) (string, error) {
	return "", nil
}
func (f *fakeIndexHost) WriteTextFile(context.Context, string, string, string) error {
	return nil
}
func (f *fakeIndexHost) Invoke(_ context.Context, sessionID, method string,
	params map[string]any, out any) error {
	f.method, f.session, f.params = method, sessionID, params
	if f.err != nil {
		return f.err
	}
	raw, _ := json.Marshal(f.result)
	return json.Unmarshal(raw, out)
}

func mountIndexHelper(t *testing.T, fake *fakeIndexHost) *seamtools.Registry {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountReadyOK(t, app, seamtools.Plugin(), nil)
	mountReadyOK(t, app, rpc.Plugin(), nil)
	if fake != nil {
		reg := kernaltest.Service[*rpc.Registry](t, app, rpc.ServiceName)
		if _, err := reg.Set(fake); err != nil {
			t.Fatal(err)
		}
	}
	manifest, err := plugin.Load("../../plugins/tool/index-helper")
	if err != nil {
		t.Fatalf("读取 index-helper 清单失败: %v", err)
	}
	p, err := loader.Lookup(loader.Options{Go: builtins.Plugins()})(manifest)
	if err != nil {
		t.Fatalf("构造 index-helper 失败: %v", err)
	}
	mountReadyOK(t, app, p, nil)
	return kernaltest.Service[*seamtools.Registry](t, app, "tools")
}

func callSearchCode(t *testing.T, reg *seamtools.Registry, args map[string]any) seamtools.Result {
	t.Helper()
	raw, err := json.Marshal(args)
	kernaltest.NoErr(t, err)
	res, err := reg.Invoke(context.Background(),
		seamtools.CallInfo{Name: "search_code", SessionID: "s1", Args: raw})
	if err != nil {
		t.Fatalf("search_code 调用失败: %v", err)
	}
	return res
}

func indexText(res seamtools.Result) string {
	if len(res.Content) == 0 {
		return ""
	}
	return res.Content[0].Text
}

func freshResult() map[string]any {
	return map[string]any{
		"hits": []map[string]any{
			{"path": "ada_go/plugins/seam/fs/fs.go", "line": 171, "endLine": 178,
				"symbol": "FS.Write", "snippet": "Write(ctx, req) (WriteResult, error)", "score": 0.9},
			{"path": "ada_go/plugins/tool/text-helper/plugin.ts", "line": 214,
				"symbol": "", "snippet": "write(path, args.content, true)", "score": 0.5},
		},
		"generation": 12, "coverage": 1.0, "pending": 0, "model": "ready",
	}
}

// 全新鲜且模型 ready:命中逐条格式化,尾行省略,details 带索引状态。
func TestSearchCodeFreshOmitsTail(t *testing.T) {
	fake := &fakeIndexHost{result: freshResult()}
	reg := mountIndexHelper(t, fake)

	res := callSearchCode(t, reg, map[string]any{"query": "fs Write", "limit": 5, "mode": "hybrid"})
	if res.Status != seamtools.StatusOK {
		t.Fatalf("应成功: %+v", res)
	}
	text := indexText(res)
	for _, want := range []string{
		"ada_go/plugins/seam/fs/fs.go:171-178 FS.Write",
		"  Write(ctx, req) (WriteResult, error)",
		"ada_go/plugins/tool/text-helper/plugin.ts:214",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("结果缺少 %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "索引 generation") {
		t.Fatalf("全新鲜时尾行应省略:\n%s", text)
	}
	if fake.method != "index.search" || fake.session != "s1" {
		t.Fatalf("应按会话调 index.search: method=%s session=%s", fake.method, fake.session)
	}
	if fake.params["query"] != "fs Write" || fake.params["limit"] != float64(5) ||
		fake.params["mode"] != "hybrid" {
		t.Fatalf("检索参数不符: %+v", fake.params)
	}
	if _, hasRoot := fake.params["root"]; hasRoot {
		t.Fatalf("工具不应传 root(宿主按会话注入): %+v", fake.params)
	}
	var details map[string]any
	if err := json.Unmarshal(res.Details, &details); err != nil {
		t.Fatalf("details 不是 JSON: %v (%s)", err, res.Details)
	}
	if details["generation"] != float64(12) || details["coverage"] != 1.0 ||
		details["pending"] != float64(0) || details["model"] != "ready" ||
		details["hits"] != float64(2) {
		t.Fatalf("details 不符: %+v", details)
	}
}

// 不新鲜(覆盖不满/有待更新/模型未就绪):尾行整行标注,无命中也标注。
func TestSearchCodeStaleShowsTail(t *testing.T) {
	result := freshResult()
	result["hits"] = []map[string]any{}
	result["coverage"] = 0.87
	result["pending"] = 3
	result["model"] = "loading"
	reg := mountIndexHelper(t, &fakeIndexHost{result: result})

	res := callSearchCode(t, reg, map[string]any{"query": "不存在的符号"})
	if res.Status != seamtools.StatusOK {
		t.Fatalf("应成功: %+v", res)
	}
	text := indexText(res)
	if !strings.Contains(text, "(无匹配") ||
		!strings.Contains(text, "（索引 generation 12，覆盖 87%，3 个文件待更新，模型 loading）") {
		t.Fatalf("不新鲜时应标注尾行:\n%s", text)
	}
	// 空结果必须明示范围:索引只覆盖当前会话工作区,无匹配不等于
	// 代码不存在,工作区外(宿主源码等)本就查不到。
	if !strings.Contains(text, "只覆盖当前会话工作区") ||
		!strings.Contains(text, "工作区外代码查不到") {
		t.Fatalf("空结果应明示索引范围:\n%s", text)
	}
}

// 全新鲜但无命中:尾行省略,范围明示仍在(常态空结果最容易被误读)。
func TestSearchCodeEmptyStatesScope(t *testing.T) {
	result := freshResult()
	result["hits"] = []map[string]any{}
	reg := mountIndexHelper(t, &fakeIndexHost{result: result})

	res := callSearchCode(t, reg, map[string]any{"query": "工作区外才有的符号"})
	if res.Status != seamtools.StatusOK {
		t.Fatalf("应成功: %+v", res)
	}
	text := indexText(res)
	if !strings.Contains(text, "只覆盖当前会话工作区") ||
		!strings.Contains(text, "search_files") {
		t.Fatalf("空结果应明示范围与回退:\n%s", text)
	}
	if strings.Contains(text, "索引 generation") {
		t.Fatalf("全新鲜时尾行应省略:\n%s", text)
	}
}

// 索引不可用(宿主报错/无宿主连接):明确失败并提示回退 search_files,不伪造结果。
func TestSearchCodeUnavailableFallsBack(t *testing.T) {
	reg := mountIndexHelper(t, &fakeIndexHost{err: errors.New("index 未启用")})
	res := callSearchCode(t, reg, map[string]any{"query": "Write"})
	if res.Status != seamtools.StatusError {
		t.Fatalf("不可用应明确失败: %+v", res)
	}
	text := indexText(res)
	if !strings.Contains(text, "代码索引不可用") || !strings.Contains(text, "index 未启用") ||
		!strings.Contains(text, "回退 search_files") {
		t.Fatalf("失败提示应含原因与回退指引:\n%s", text)
	}

	// 没有宿主连接(headless)同样明确失败。
	reg = mountIndexHelper(t, nil)
	res = callSearchCode(t, reg, map[string]any{"query": "Write"})
	if res.Status != seamtools.StatusError ||
		!strings.Contains(indexText(res), "回退 search_files") {
		t.Fatalf("无宿主连接应明确失败并提示回退: %+v", res)
	}
}
