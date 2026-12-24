package chain

import (
	"context"
	"errors"
	"testing"
)

type svc interface{ Name() string }

type impl struct{ name string }

func (i impl) Name() string { return i.name }

func wrap(tag string) func(svc) svc {
	return func(inner svc) svc { return impl{name: tag + "(" + inner.Name() + ")"} }
}

func testOptions() Options {
	return Options{
		NilBase:       func() error { return errors.New("nil base") },
		DuplicateBase: func() error { return errors.New("dup base") },
		NilDecorator:  func() error { return errors.New("nil decorator") },
		NoBase:        func() error { return errors.New("no base") },
	}
}

func TestChainComposeOrder(t *testing.T) {
	c := New[svc](testOptions())
	if _, err := c.Get(); err == nil || err.Error() != "no base" {
		t.Fatalf("无底座 Get 应报 NoBase,得 %v", err)
	}
	if _, err := c.Install(nil); err == nil {
		t.Fatal("Install(nil) 应报错")
	}
	disposeBase, err := c.Install(impl{name: "base"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Install(impl{name: "other"}); err == nil {
		t.Fatal("重复 Install 应报错")
	}
	if _, err := c.Decorate(nil, 1); err == nil {
		t.Fatal("Decorate(nil) 应报错")
	}
	// priority 高者在外层,同级后注册者在外层。
	if _, err := c.Decorate(wrap("low"), 100); err != nil {
		t.Fatal(err)
	}
	disposeHigh, err := c.Decorate(wrap("high"), 200)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Decorate(wrap("same"), 200); err != nil {
		t.Fatal(err)
	}
	got, err := c.Get()
	if err != nil {
		t.Fatal(err)
	}
	if want := "same(high(low(base)))"; got.Name() != want {
		t.Fatalf("组装顺序 = %s,want %s", got.Name(), want)
	}
	if applied := c.Applied(); len(applied) != 3 || applied[0] != 200 || applied[1] != 200 || applied[2] != 100 {
		t.Fatalf("Applied 应为外到内优先级,得 %v", applied)
	}
	if ids := c.AppliedIDs(); len(ids) != 3 || ids[0] != 1 || ids[2] != 3 {
		t.Fatalf("AppliedIDs 应为升序 id,得 %v", ids)
	}
	// 装饰器 disposer 摘除且可重复调用。
	if err := disposeHigh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := disposeHigh(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ = c.Get()
	if want := "same(low(base))"; got.Name() != want {
		t.Fatalf("摘除后组装 = %s,want %s", got.Name(), want)
	}
	// 底座 disposer 只摘底座,装饰器保留给下一个底座。
	if err := disposeBase(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(); err == nil {
		t.Fatal("底座摘除后 Get 应报错")
	}
	if _, err := c.Install(impl{name: "next"}); err != nil {
		t.Fatal(err)
	}
	got, _ = c.Get()
	if want := "same(low(next))"; got.Name() != want {
		t.Fatalf("新底座应继承装饰器,得 %s", got.Name())
	}
	// 旧 disposer 重复调用不误摘新底座。
	if err := disposeBase(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(); err != nil {
		t.Fatalf("旧 disposer 不应摘新底座: %v", err)
	}
}

func TestChainResetOnBaseDispose(t *testing.T) {
	opts := testOptions()
	opts.ResetOnBaseDispose = true
	c := New[svc](opts)
	disposeBase, err := c.Install(impl{name: "base"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Decorate(wrap("d"), 100); err != nil {
		t.Fatal(err)
	}
	if err := disposeBase(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ids := c.AppliedIDs(); len(ids) != 0 {
		t.Fatalf("Reset 语义应清空装饰器,得 %v", ids)
	}
	if _, err := c.Install(impl{name: "next"}); err != nil {
		t.Fatal(err)
	}
	got, _ := c.Get()
	if got.Name() != "next" {
		t.Fatalf("Reset 后新底座不应带旧装饰器,得 %s", got.Name())
	}
}

func TestDecoratorsApply(t *testing.T) {
	d := NewDecorators[svc](func() error { return errors.New("nil decorator") })
	if _, err := d.Decorate(nil, 1); err == nil {
		t.Fatal("Decorate(nil) 应报错")
	}
	if _, err := d.Decorate(wrap("a"), 100); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Decorate(wrap("b"), 200); err != nil {
		t.Fatal(err)
	}
	if got := d.Apply(impl{name: "base"}).Name(); got != "b(a(base))" {
		t.Fatalf("Apply 顺序 = %s", got)
	}
}
