package caps_test

// 词表对齐门禁:caps 与 host 两套词表由贡献者 vocab.json 声明、生成聚合,
// 映射目标必须落在词表内,未知词一律非法(不静默)。

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/caps/vocabgen"
)

func TestHostVocabulary(t *testing.T) {
	namespaces := caps.HostNamespaces()
	if len(namespaces) == 0 {
		t.Fatal("host 词表不能为空")
	}
	seen := map[string]bool{}
	for _, ns := range namespaces {
		if seen[ns] {
			t.Fatalf("host 词表重复 %q", ns)
		}
		seen[ns] = true
		if !caps.ValidHostNamespace(ns) {
			t.Fatalf("词表内命名空间 %q 应合法", ns)
		}
	}
	if !caps.ValidHostNamespace("*") {
		t.Fatal("通配 * 应合法")
	}
	for _, bad := range []string{"", "shelll", "filesystem", "FS", "rpc", "exec", "store"} {
		if caps.ValidHostNamespace(bad) {
			t.Fatalf("未知 host 命名空间 %q 应非法", bad)
		}
	}
}

func TestCapHostMappingAligned(t *testing.T) {
	// 每个 caps 命名空间都有映射登记,映射目标都在 host 词表内。
	for _, capNS := range caps.CapNamespaces() {
		hosts, ok := caps.HostNamespacesForCap(caps.Cap(capNS))
		if !ok {
			t.Fatalf("caps 命名空间 %q 没有映射登记", capNS)
		}
		for _, h := range hosts {
			if !caps.ValidHostNamespace(h) || h == "*" {
				t.Fatalf("caps %q 映射到词表外 host 命名空间 %q", capNS, h)
			}
		}
	}
	// Parse 接受的 caps 命名空间与映射表一致:词表外一律拒绝。
	for _, bad := range []string{"shell", "net.fetch", "host.call", "env.read", "tools.invoke"} {
		if _, err := caps.Parse(bad); err == nil {
			t.Fatalf("未知 caps %q 应被拒绝", bad)
		}
	}
	// 对应关系抽查:同一资源的两个入口同名或明确对应。
	cases := map[caps.Cap][]string{
		"fs.read":         {"fs"},
		"fs.write":        {"fs"},
		"exec":            {"shell", "jobs"},
		"secrets.API_KEY": {"secrets"},
		"rpc.call":        {"host"},
		"rpc.listen.tcp":  {"net"},
		"config.bot":      {},
		"ui":              {},
	}
	for c, want := range cases {
		got, ok := caps.HostNamespacesForCap(c)
		if !ok || len(got) != len(want) {
			t.Fatalf("%s 映射应为 %v,实际 %v", c, want, got)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s 映射应为 %v,实际 %v", c, want, got)
			}
		}
	}
	if _, ok := caps.HostNamespacesForCap("nope"); ok {
		t.Fatal("未知 caps 命名空间不应有映射")
	}
	// 反向:有 caps 对应的 host 命名空间能查回;纯 host 入口返回空但合法。
	if got, ok := caps.CapsForHostNamespace("fs"); !ok || len(got) != 1 || got[0] != "fs" {
		t.Fatalf("host fs 应对应 caps fs,实际 %v ok=%v", got, ok)
	}
	if got, ok := caps.CapsForHostNamespace("prompt"); !ok || len(got) != 0 {
		t.Fatalf("host prompt 无 caps 对应,应返回空且合法,实际 %v ok=%v", got, ok)
	}
	if _, ok := caps.CapsForHostNamespace("shelll"); ok {
		t.Fatal("未知 host 命名空间应非法")
	}
}

func TestCapFormsAlignedWithParse(t *testing.T) {
	// 形态词表与 Parse 语法对齐:自由段代入示例名后必须能解析,
	// 且每个 caps 命名空间至少有一个形态(SDK 生成据此产出 Cap 类型)。
	forms := caps.CapForms()
	if len(forms) == 0 {
		t.Fatal("cap 形态词表不能为空")
	}
	seen := map[string]bool{}
	covered := map[string]bool{}
	for _, form := range forms {
		if seen[form] {
			t.Fatalf("cap 形态重复 %q", form)
		}
		seen[form] = true
		probe := form
		if len(probe) > 2 && probe[len(probe)-2:] == ".*" {
			probe = probe[:len(probe)-1] + "example"
		}
		c, err := caps.Parse(probe)
		if err != nil {
			t.Fatalf("cap 形态 %q(代入 %q)应能被 Parse 接受: %v", form, probe, err)
		}
		covered[c.Namespace()] = true
	}
	for _, ns := range caps.CapNamespaces() {
		if !covered[ns] {
			t.Fatalf("caps 命名空间 %q 没有形态登记", ns)
		}
	}
	// 信任等级词表与 ValidTrust 对齐。
	for _, level := range caps.TrustLevels() {
		if !caps.ValidTrust(level) {
			t.Fatalf("信任等级 %q 应合法", level)
		}
	}
	if caps.ValidTrust("root") {
		t.Fatal("未知信任等级应非法")
	}
}

// TestVocabGeneratedUpToDate:vocab_gen.go 必须与全仓 vocab.json
// 声明的聚合生成逐字节一致——贡献者改声明漏跑 go generate 即变红,
// 中心词表不靠手抄维护。
func TestVocabGeneratedUpToDate(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	generated, err := vocabgen.Generate(root)
	if err != nil {
		t.Fatal(err)
	}
	committed, err := os.ReadFile("vocab_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(generated, committed) {
		t.Fatal("vocab_gen.go 与 vocab.json 声明不一致,请跑 go generate ./platform/caps/...")
	}
}
