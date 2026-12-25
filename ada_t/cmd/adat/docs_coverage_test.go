package main

// 对外 API 文档覆盖率门禁(批 H5):adat 的每个子命令(含 plugin
// 的二级子命令)必须出现在 ada_go/docs/plugin-api-reference.md。
// 子命令从 main.go / plugin.go 的分发 switch 静态抽取;新增命令
// 先补参考页,再加 case。

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestAdatSubcommandsDocumented(t *testing.T) {
	const ref = "../../../ada_go/docs/plugin-api-reference.md"
	raw, err := os.ReadFile(ref)
	if err != nil {
		t.Fatalf("读文档 %s 失败: %v(文档被移动时同步改本门禁的路径)", ref, err)
	}
	doc := string(raw)

	extract := func(file, switchMark string) []string {
		t.Helper()
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("读 %s 失败: %v", file, err)
		}
		body := string(src)
		start := strings.Index(body, switchMark)
		if start < 0 {
			t.Fatalf("%s 里找不到分发 switch %q,分发形态可能已变,请同步更新本门禁", file, switchMark)
		}
		var out []string
		for _, m := range regexp.MustCompile(`case "([a-z][a-z-]*)":`).FindAllStringSubmatch(body[start:], -1) {
			out = append(out, m[1])
		}
		return out
	}

	// 一级子命令:help/-h/--help 不是命令,抽取正则只认小写词,
	// help 会被抽到,单独跳过。
	top := extract("main.go", "switch os.Args[1] {")
	checked := 0
	for _, cmd := range top {
		if cmd == "help" {
			continue
		}
		checked++
		if !strings.Contains(doc, "adat "+cmd) {
			t.Errorf("adat 子命令 %q 未出现在 %s,请在参考页补一节(签名/示例/判读)", cmd, ref)
		}
	}
	if checked < 8 {
		t.Fatalf("adat 一级子命令抽取异常:只抽到 %v,抽取口径可能已失效", top)
	}
	// plugin 二级子命令(build/show/verify)。
	sub := extract("plugin.go", "switch args[0] {")
	if len(sub) < 3 {
		t.Fatalf("adat plugin 二级子命令抽取异常:只抽到 %v,抽取口径可能已失效", sub)
	}
	for _, cmd := range sub {
		if !strings.Contains(doc, "adat plugin "+cmd) {
			t.Errorf("adat plugin 子命令 %q 未出现在 %s,请在参考页补一节(签名/示例/判读)", cmd, ref)
		}
	}
}
