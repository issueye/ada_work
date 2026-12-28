package plugin

// 安装索引的信任语义:桌面采信安装期验签结论,不再自己推 rank(ADR 0027 §2.4)。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
