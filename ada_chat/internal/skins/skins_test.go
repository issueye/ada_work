package skins

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParsedColorAcceptsOnlyBowelColorSyntax(t *testing.T) {
	valid := []struct {
		in   string
		want RGBA
	}{
		{"#BD481B", RGBA{0xBD, 0x48, 0x1B, 255}},
		{"#bd481b", RGBA{0xBD, 0x48, 0x1B, 255}},
		{"#11223344", RGBA{0x11, 0x22, 0x33, 0x44}},
		{"#112233@0.5", RGBA{0x11, 0x22, 0x33, 128}},
		{"#112233@0", RGBA{0x11, 0x22, 0x33, 0}},
		{"#112233@1", RGBA{0x11, 0x22, 0x33, 255}},
		{"#112233@0.075", RGBA{0x11, 0x22, 0x33, 19}},
	}
	for _, tc := range valid {
		got, err := ParsedColor(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParsedColor(%q)=%v, %v; want %v", tc.in, got, err, tc.want)
		}
	}
	for _, in := range []string{
		"", "red", "#fff", "#1122334", "#112233445", "#gg2233", "112233",
		"#112233@NaN", "#112233@Inf", "#112233@-0.1", "#112233@1.1",
		"#112233@0x1p-1", "#112233@1e-1", "#112233@+0.5", "#112233@0.5@0.5",
	} {
		if got, err := ParsedColor(in); err == nil {
			t.Errorf("ParsedColor(%q)=%v，应拒绝非法格式", in, got)
		}
	}
}

func TestPaletteValidationRequiresOpaqueTextAndSurfaces(t *testing.T) {
	base, _ := Lookup("sakura")
	bad := base.Clone()
	bad.Light.Ink = "#202020@0.8"
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "opaque") {
		t.Fatalf("半透明正文墨色应被拒绝, got %v", err)
	}
	ok := base.Clone()
	ok.Light.Hair = "#783246@0.13"
	if err := ok.Validate(); err != nil {
		t.Fatalf("装饰性 hair 应允许半透明: %v", err)
	}
}

func TestParseHandlesBOMAndRejectsInvalidUTF8AndOversize(t *testing.T) {
	src, _ := Lookup("sakura")
	src.Names["zh"] = "樱"
	raw, err := json.Marshal(src)
	if err != nil {
		t.Fatal(err)
	}
	bom := append([]byte{0xef, 0xbb, 0xbf}, raw...)
	if got, err := parse(bom, "sakura"); err != nil || got.Name() != "樱" {
		t.Fatalf("UTF-8 BOM 应被接受并正确解码: got=%v err=%v", got, err)
	}
	if _, err := parse(raw[len(raw)-1:], "sakura"); err == nil {
		t.Fatal("截断 JSON 应被拒绝")
	}
	if _, err := parse([]byte("{\"format\":1,\"id\":\"sakura\",\"names\":{\"zh\":\"\xff\"}}"), "sakura"); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("非法 UTF-8 应明确报错, got %v", err)
	}
	if _, err := parse([]byte{0xef, 0xbb, 0xbf}, "sakura"); err == nil {
		t.Fatal("只有 BOM 的空包应被拒绝")
	}
	if _, err := parse(bytes.Repeat([]byte{' '}, 256*1024+1), "sakura"); err == nil || !strings.Contains(err.Error(), "256 KiB") {
		t.Fatalf("超过 256 KiB 应被拒绝, got %v", err)
	}
}

func TestLoadDirReadsRegularFilesAndRejectsSpecialTargets(t *testing.T) {
	root := t.TempDir()
	// 目录占用 skin.json 名称（跨平台稳定的非普通文件）。
	asDir := filepath.Join(root, "as-dir")
	if err := os.MkdirAll(filepath.Join(asDir, "skin.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadDir(asDir); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("skin.json 为目录应被拒绝, got %v", err)
	}
	// 超限文件必须在读取上限内被拒绝（不需要先整份读入）。
	hugeDir := filepath.Join(root, "huge")
	if err := os.MkdirAll(hugeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hugeDir, "skin.json"), bytes.Repeat([]byte{' '}, 256*1024+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadDir(hugeDir); err == nil || !strings.Contains(err.Error(), "256 KiB") {
		t.Fatalf("超限 skin.json 应被拒绝, got %v", err)
	}
	// 符号链接即使指向合法普通文件也拒绝；Windows 无权限创建时跳过该子断言。
	src, _ := Lookup("sakura")
	data, _ := json.Marshal(src)
	targetDir := filepath.Join(root, "target")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(targetDir, "skin.json")
	if err := os.WriteFile(target, data, 0o644); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(root, "linked")
	if err := os.MkdirAll(linkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(linkDir, "skin.json")); err != nil {
		t.Logf("当前平台不允许创建文件符号链接，跳过链接子断言: %v", err)
	} else if _, err := LoadDir(linkDir); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("符号链接 skin.json 应被拒绝, got %v", err)
	}
	// 正常文件仍可读取；缺失根目录对 LoadInstalled 是正常空集。
	good := filepath.Join(root, "sakura")
	if err := os.MkdirAll(good, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(good, "skin.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if p, err := LoadDir(good); err != nil || p == nil || p.ID != "sakura" {
		t.Fatalf("正常 skin.json 加载失败: p=%v err=%v", p, err)
	}
	packs, findings := LoadInstalled(filepath.Join(root, "missing"))
	if len(packs) != 0 || len(findings) != 0 {
		t.Fatalf("缺失皮肤目录应为空且无错误: %v %v", packs, findings)
	}
	// LoadInstalled 只扫描直接的 id 目录；隔离根目录中 as-dir/huge 产生
	// 两条 findings，合法 sakura 仍应被加载。
	scanRoot := t.TempDir()
	for _, rel := range []string{filepath.Join("as-dir", "skin.json"), "huge"} {
		if err := os.MkdirAll(filepath.Join(scanRoot, rel), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(scanRoot, "huge", "skin.json"), bytes.Repeat([]byte{' '}, 256*1024+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(scanRoot, "sakura"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scanRoot, "sakura", "skin.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, findings := LoadInstalled(scanRoot)
	if len(loaded) != 1 || loaded[0].ID != "sakura" {
		t.Fatalf("坏包旁的合法包仍应载入: %v", loaded)
	}
	if len(findings) != 2 {
		t.Fatalf("应报告 as-dir 与 huge 两个坏包，got %v", findings)
	}
	for _, f := range findings {
		if f == nil || errors.Is(f, os.ErrNotExist) {
			t.Fatalf("坏包 finding 不应为缺失错误: %v", f)
		}
	}
}
