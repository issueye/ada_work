package ada_plugin

import (
	"strings"
	"testing"
)

func validSpec() *Spec {
	return &Spec{
		APIVersion: 1,
		Dir:        "ui",
		Entry:      "HelloCard",
		Components: []string{"HelloCard", "HelloSide"},
		Slots: []Slot{
			{Slot: "sidebar.item", Component: "HelloSide", Order: 10, Width: 220},
			{Slot: "composer.action", Component: "HelloCard"},
		},
		Capabilities: []string{"host.bots.list", "host.*.append"},
	}
}

func TestSpecValidateOK(t *testing.T) {
	if err := validSpec().Validate(); err != nil {
		t.Fatalf("合法 ui 段被拒绝: %v", err)
	}
	if err := (&Spec{APIVersion: 1, Entry: "E", Dir: "."}).Validate(); err != nil {
		t.Fatalf("旧布局(dir=.)应合法: %v", err)
	}
	if got := validSpec().UIDir(); got != "ui" {
		t.Fatalf("UIDir = %q", got)
	}
	if got := (&Spec{}).UIDir(); got != "ui" {
		t.Fatalf("缺省 UIDir = %q", got)
	}
}

func TestSpecValidateErrors(t *testing.T) {
	cases := map[string]func(*Spec){
		"apiVersion 错": func(s *Spec) { s.APIVersion = 2 },
		"entry 为空":     func(s *Spec) { s.Entry = "" },
		"entry 非法":     func(s *Spec) { s.Entry = "a/b" },
		"dir 越界":       func(s *Spec) { s.Dir = "../x" },
		"dir 绝对":       func(s *Spec) { s.Dir = "/ui" },
		"dir 反斜杠":      func(s *Spec) { s.Dir = `ui\x` },
		"组件重复":         func(s *Spec) { s.Components = []string{"A", "A"} },
		"entry 不在组件表":  func(s *Spec) { s.Components = []string{"Other"} },
		"槽位缺名字":        func(s *Spec) { s.Slots = []Slot{{Component: "HelloCard"}} },
		"槽位缺组件":        func(s *Spec) { s.Slots = []Slot{{Slot: "sidebar.item"}} },
		"槽位标题超限": func(s *Spec) {
			s.Slots = []Slot{{Slot: "command", Component: "HelloCard", Title: strings.Repeat("题", SlotTitleMax+1)}}
		},
		"槽位说明超限": func(s *Spec) {
			s.Slots = []Slot{{Slot: "command", Component: "HelloCard", Title: "指令", Description: strings.Repeat("说", SlotDescriptionMax+1)}}
		},
		"槽位重复": func(s *Spec) {
			s.Slots = []Slot{{Slot: "s", Component: "HelloCard"}, {Slot: "s", Component: "HelloCard"}}
		},
		"负尺寸":  func(s *Spec) { s.Slots = []Slot{{Slot: "s", Component: "HelloCard", Width: -1}} },
		"能力非法": func(s *Spec) { s.Capabilities = []string{"host .x"} },
		"能力重复": func(s *Spec) { s.Capabilities = []string{"host.a.b", "host.a.b"} },
		"摘要非法": func(s *Spec) { s.Digest = "sha256:xyz" },
	}
	for name, mutate := range cases {
		s := validSpec()
		mutate(s)
		if err := s.Validate(); err == nil {
			t.Errorf("%s 应被拒绝", name)
		}
	}
}

func TestSpecAllows(t *testing.T) {
	s := validSpec()
	cases := map[string]bool{
		"host.bots.list":     true,
		"host.sessions.list": false,
		"host.x.append":      true,
		"user.flow.run":      false,
	}
	for cap, want := range cases {
		if got := s.Allows(cap); got != want {
			t.Errorf("Allows(%q) = %v, want %v", cap, got, want)
		}
	}
	star := &Spec{APIVersion: 1, Entry: "E", Capabilities: []string{"*"}}
	if !star.Allows("whatever.deep") {
		t.Fatal("* 应匹配任意能力")
	}
	if strings.Contains(star.UIDir(), "..") {
		t.Fatal("缺省目录不应越界")
	}
}
