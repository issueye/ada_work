package subagent_test

// seam/subagent 的最小契约:注册/选择与注册顺序无关,无后端时 fail-closed。

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/subagent"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type fakeBackend struct {
	name string
	got  subagent.Request
}

func (f *fakeBackend) Name() string { return f.name }

func (f *fakeBackend) Run(_ context.Context, req subagent.Request) (subagent.Result, error) {
	f.got = req
	return subagent.Result{Status: tools.StatusOK, Summary: "done", ChildSessionID: "child-1"}, nil
}

func TestRegistrySelectsByNameAndRuns(t *testing.T) {
	app := kernaltest.New(kernaltest.Options{})
	defer func() { _ = app.Stop(context.Background()) }()
	if _, err := app.Plugin(subagent.Plugin(), contract.NewConfig(nil)); err != nil {
		t.Fatal(err)
	}
	raw, err := app.Root().Service("subagent")
	if err != nil {
		t.Fatal(err)
	}
	reg := raw.(*subagent.Registry)

	a := &fakeBackend{name: "aaa"}
	b := &fakeBackend{name: "zzz"}
	if _, err := reg.Register(b); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Register(a); err != nil { // 后注册不应取代默认
		t.Fatal(err)
	}
	if got := reg.Names(); len(got) != 2 || got[0] != "aaa" || got[1] != "zzz" {
		t.Fatalf("Names = %v", got)
	}
	res, err := reg.Run(context.Background(), "", subagent.Request{ParentSessionID: "p", Agent: "explore", Prompt: "hi"})
	if err != nil || res.Status != tools.StatusOK || res.Summary != "done" {
		t.Fatalf("Run = %+v %v", res, err)
	}
	if a.got.Agent != "explore" || a.got.ParentSessionID != "p" {
		t.Fatalf("请求没有透传: %+v", a.got)
	}
	if _, err := reg.Register(&fakeBackend{name: "aaa"}); err == nil {
		t.Fatal("同名后端应拒绝")
	}
}

func TestRegistryNoBackend(t *testing.T) {
	app := kernaltest.New(kernaltest.Options{})
	defer func() { _ = app.Stop(context.Background()) }()
	if _, err := app.Plugin(subagent.Plugin(), contract.NewConfig(nil)); err != nil {
		t.Fatal(err)
	}
	raw, _ := app.Root().Service("subagent")
	reg := raw.(*subagent.Registry)
	if _, err := reg.Run(context.Background(), "", subagent.Request{}); err == nil {
		t.Fatal("没有后端时应返回 EUNIMPLEMENTED")
	}
}
