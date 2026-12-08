package adat

// 安装索引的信任语义:桌面采信安装期验签结论,不再自己推 rank(ADR 0027 §2.4)。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_t/plugin"
)

func TestReadInstallIndex(t *testing.T) {
	dir := t.TempDir()
	body := `{"entries":[
	  {"id":"ui-demo","version":"0.1.0","trust":"official","signed":true,"digest":"sha256:` + strings.Repeat("a", 64) + `"},
	  {"id":"ui-demo","version":"0.2.0","trust":"verified","signed":false}
	]}`
	if err := os.WriteFile(filepath.Join(dir, IndexFile), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	recs, found, err := ReadInstallIndex(dir)
	if err != nil || !found {
		t.Fatalf("ReadInstallIndex = %v, found=%v, err=%v", recs, found, err)
	}
	// 同一 id 多版本:索引按 id+version 升序写出,最后一条(最高版本)生效。
	rec := recs["ui-demo"]
	if rec.Trust != "verified" || rec.Signed {
		t.Fatalf("应以最高版本条目为准: %+v", rec)
	}

	// 没有索引的根:found=false 且不报错,调用方按开发模式处理。
	if _, found, err := ReadInstallIndex(t.TempDir()); err != nil || found {
		t.Fatalf("无索引目录应返回 found=false,nil: found=%v err=%v", found, err)
	}

	// 损坏的索引:found=true + 错误,不能静默当成「没有索引」。
	bad := t.TempDir()
	if err := os.WriteFile(filepath.Join(bad, IndexFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, found, err := ReadInstallIndex(bad); err == nil || !found {
		t.Fatalf("损坏索引应报错且 found=true: found=%v err=%v", found, err)
	}
}

func TestPluginTrustFromIndex(t *testing.T) {
	m := &plugin.Manifest{
		ID: "ui-demo", Version: "0.1.0", Kind: "go",
		Digest: "sha256:" + strings.Repeat("a", 64),
	}
	trust := PluginTrust{Index: map[string]TrustRecord{
		"ui-demo": {Trust: "official", Signed: true, Digest: m.Digest},
	}}
	// 索引已给结论:没有 keyring、清单也没有签名也要放行。
	if err := trust.verify(nil, m); err != nil {
		t.Fatalf("安装索引已验签的插件应被信任: %v", err)
	}

	// 索引摘要与清单摘要不一致:说明其一被改过,必须拒绝。
	m.Digest = "sha256:" + strings.Repeat("b", 64)
	if err := trust.verify(nil, m); err == nil {
		t.Fatal("索引摘要与清单不符应拒绝")
	}

	// 不在索引里的插件不走索引结论:仍按原策略要求签名。
	other := &plugin.Manifest{ID: "unknown", Version: "0.1.0", Kind: "go"}
	t2 := PluginTrust{RequireSignature: true, Index: trust.Index}
	if err := t2.verify(nil, other); err == nil {
		t.Fatal("未列入索引的插件应走签名策略并被拒绝")
	}
}
