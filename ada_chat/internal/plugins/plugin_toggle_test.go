package plugins

// 停用的插件不该被装载,但目录要记下来(供运行期启用)。

import (
	"os"
	"path/filepath"
	"testing"

	"ada_chat/internal/app"
)

func TestDisabledPluginSkippedAtLoad(t *testing.T) {
	a := &app.App{}
	app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	// 停用一个稍后会放进目录的插件。
	if _, err := a.SetPluginEnabled("skipme", false); err != nil {
		t.Fatal(err)
	}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建宿主: %v", err)
	}
	h.Start()
	t.Cleanup(h.Stop)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(`{
  "id": "skipme", "version": "0.1.0", "kind": "ui",
  "ui": {"apiVersion": 1, "dir": ".", "entry": "Skip", "components": ["Skip"],
         "slots": [{"slot": "panel.right", "component": "Skip"}], "capabilities": []}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Skip.aui"),
		[]byte("<meta>\n{ \"name\": \"Skip\" }\n</meta>\n<template><Text>x</Text></template>\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	id, err := h.LoadDir(dir)
	if err != nil {
		t.Fatalf("停用不该报错(那是用户选择): %v", err)
	}
	if id != "" {
		t.Fatalf("停用的插件不该装载,得到 %q", id)
	}
	for _, p := range h.Plugins() {
		if p.ID == "skipme" {
			t.Fatal("停用的插件出现在已装载列表里")
		}
	}
	// 目录要记下来,否则「启用」无从重新装载。
	if got, ok := h.PluginDir("skipme"); !ok || got != dir {
		t.Fatalf("应记住来源目录以供启用: ok=%v dir=%q", ok, got)
	}
	// 顺序与界面一致:先写配置(意图),再让宿主重新装载。
	// 只调 SetEnabled 而不改配置会被跳过——装载路径会再查一次。
	if _, err := a.SetPluginEnabled("skipme", true); err != nil {
		t.Fatal(err)
	}
	if err := h.SetEnabled("skipme", true); err != nil {
		t.Fatalf("启用失败: %v", err)
	}
	found := false
	for _, p := range h.Plugins() {
		if p.ID == "skipme" {
			found = true
		}
	}
	if !found {
		t.Fatal("启用后应装载上")
	}
}
