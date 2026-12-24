package mmnode_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_jsrt/compile"
	"github.com/issueye/ada_jsrt/jsrt"
	"github.com/issueye/ada_jsrt/mmnode"
)

// depsFixture 落一个带三类依赖的项目:ESM 包(子路径 + 宿主模块)、
// CJS 包(传递 require)、scoped 包。版本声明覆盖 ^1 与 ^0 两种形态。
func depsFixture(t *testing.T) string {
	t.Helper()
	return writeTree(t, map[string]string{
		"package.json": `{"name":"demo","dependencies":{"tiny":"^1.0.0","cjsy":"^0.2.0","@acme/util":"1.0.0"}}`,
		"node_modules/tiny/package.json": `{"name":"tiny","version":"1.2.0","type":"module",` +
			`"exports":{".":"./index.js","./sub":"./sub.js"}}`,
		"node_modules/tiny/index.js": `
import path from "node:path";
import fs from "fs";
export const greet = (n) => "hi " + n + path.sep + typeof fs.readFileSync;
`,
		"node_modules/tiny/sub.js":             `export const sub = 7;`,
		"node_modules/cjsy/package.json":       `{"name":"cjsy","version":"0.2.3","main":"index.js"}`,
		"node_modules/cjsy/index.js":           `const inner = require("./inner.js"); module.exports = { val: inner.val + 1 };`,
		"node_modules/cjsy/inner.js":           `exports.val = 41;`,
		"node_modules/@acme/util/package.json": `{"name":"@acme/util","version":"1.0.0","type":"module","main":"index.js"}`,
		"node_modules/@acme/util/index.js":     `export const tag = "acme";`,
		"plugin.ts": `
import { greet } from "tiny";
import { sub } from "tiny/sub";
import cjsy from "cjsy";
import { tag } from "@acme/util";
export function main(): number {
  console.log(greet(tag) + " " + sub + " " + cjsy.val);
  return sub + cjsy.val;
}
`,
	})
}

// 1. 有依赖的脚本能跑;构建出的插件产物自包含——删掉 node_modules 后
// 仍能被 ParseArtifact 校验并在 jsrt 里执行,锁定清单记录实际版本与 digest。
func TestDepsBundledPluginArtifactRuns(t *testing.T) {
	root := depsFixture(t)
	out := &capture{}
	res, err := mmnode.Run(context.Background(), mmnode.Options{
		Root: root, Entry: "plugin.ts", Print: out.print,
	})
	if err != nil {
		t.Fatalf("有依赖脚本运行失败: %v", err)
	}
	if res.ExitCode != 49 || !strings.Contains(out.text(), "hi acme/function 7 42") {
		t.Fatalf("运行结果不对: code=%d out=%q", res.ExitCode, out.text())
	}

	art, _, err := mmnode.BuildArtifact(mmnode.Options{Root: root, Entry: "plugin.ts", ForPlugin: true})
	if err != nil {
		t.Fatalf("构建插件产物失败: %v", err)
	}
	if len(art.Deps) != 4 {
		t.Fatalf("锁定清单应有 4 条(tiny、tiny/sub、cjsy、@acme/util),实际 %+v", art.Deps)
	}
	bySpec := map[string]compile.Dependency{}
	for _, d := range art.Deps {
		bySpec[d.Specifier] = d
		if d.Digest != compile.ContentDigest(art.Files[d.File]) {
			t.Fatalf("依赖 %q 的锁定 digest 与 bundle 内容不符", d.Specifier)
		}
		if name, ok := art.Resolve("plugin.ts", d.Specifier); !ok || name != d.File {
			t.Fatalf("Resolve(%q) 应指向 bundle %q,实际 %q(%v)", d.Specifier, d.File, name, ok)
		}
	}
	if bySpec["tiny"].Version != "1.2.0" || bySpec["cjsy"].Version != "0.2.3" ||
		bySpec["@acme/util"].Name != "@acme/util" || bySpec["tiny/sub"].Name != "tiny" {
		t.Fatalf("锁定清单的包名/实际版本不对: %+v", art.Deps)
	}
	if _, ok := art.Resolve("plugin.ts", "not-declared"); ok {
		t.Fatalf("未声明的裸说明符不应能解析")
	}

	// 产物落盘往返 + 脱离 node_modules 执行:运行时不读磁盘依赖。
	raw, err := art.JSON()
	if err != nil {
		t.Fatalf("产物序列化失败: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(root, "node_modules")); err != nil {
		t.Fatal(err)
	}
	back, err := compile.ParseArtifact(raw)
	if err != nil {
		t.Fatalf("产物往返校验失败: %v", err)
	}
	// 依赖 bundle 里 import 了 fs:与插件宿主一样给 FS 权限(只读即可)。
	rt, err := jsrt.New(context.Background(), jsrt.Options{
		Artifact: back, Permissions: readOnlyPerms(root),
	})
	if err != nil {
		t.Fatalf("产物装配失败: %v", err)
	}
	defer func() { _ = rt.Close(context.Background()) }()
	got, err := rt.Call(context.Background(), "main")
	if err != nil {
		t.Fatalf("产物执行失败: %v", err)
	}
	if got != int64(49) && got != float64(49) && got != 49 {
		t.Fatalf("产物 main 应返回 49,实际 %v(%T)", got, got)
	}

	// check 同样走声明门控与打包,不执行也应拿到带清单的产物。
	root2 := depsFixture(t)
	chk, err := mmnode.Check(mmnode.Options{Root: root2, Entry: "plugin.ts"})
	if err != nil {
		t.Fatalf("check 失败: %v", err)
	}
	if chk.Artifact == nil || len(chk.Artifact.Deps) != 4 || len(chk.Problems) != 0 {
		t.Fatalf("check 产物不对: deps=%v problems=%v", chk.Artifact, chk.Problems)
	}
}

// 2. 声明门控的拒绝矩阵:没 package.json、未声明、声明未装、版本不符
// (含 ^0 的上界),每一格都要报出依赖名与修法,而不是静默回退。
func TestDepsDeclarationGate(t *testing.T) {
	script := `import { x } from "tiny"; export function main() { return x; }`
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{
			name:  "没有 package.json",
			files: map[string]string{"script.ts": script},
			want:  "package.json",
		},
		{
			name: "未声明",
			files: map[string]string{
				"script.ts":    script,
				"package.json": `{"dependencies":{"other":"1.0.0"}}`,
			},
			want: "未在 package.json",
		},
		{
			name: "声明未装",
			files: map[string]string{
				"script.ts":    script,
				"package.json": `{"dependencies":{"tiny":"^1.0.0"}}`,
			},
			want: "未安装",
		},
		{
			name: "大版本不符",
			files: map[string]string{
				"script.ts":                      script,
				"package.json":                   `{"dependencies":{"tiny":"^1.0.0"}}`,
				"node_modules/tiny/package.json": `{"name":"tiny","version":"2.0.0","main":"index.js"}`,
				"node_modules/tiny/index.js":     `export const x = 1;`,
			},
			want: "不符",
		},
		{
			name: "^0 上界不符",
			files: map[string]string{
				"script.ts":                      script,
				"package.json":                   `{"dependencies":{"tiny":"^0.2.0"}}`,
				"node_modules/tiny/package.json": `{"name":"tiny","version":"0.3.0","main":"index.js"}`,
				"node_modules/tiny/index.js":     `export const x = 1;`,
			},
			want: "不符",
		},
		{
			name: "相对路径直达 node_modules",
			files: map[string]string{
				"script.ts":                      `import { x } from "./node_modules/tiny/index.js"; export function main() { return x; }`,
				"package.json":                   `{"dependencies":{"tiny":"^1.0.0"}}`,
				"node_modules/tiny/package.json": `{"name":"tiny","version":"1.0.0","main":"index.js"}`,
				"node_modules/tiny/index.js":     `export const x = 1;`,
			},
			want: "不能用相对路径直接 import",
		},
		{
			name: "URL 说明符",
			files: map[string]string{
				"script.ts": `import x from "https://example.com/x.js"; export function main() { return x; }`,
			},
			want: "不从 URL",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := writeTree(t, c.files)
			_, err := mmnode.Run(context.Background(), mmnode.Options{Root: root, Entry: "script.ts"})
			if err == nil {
				t.Fatalf("应当被拒绝")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("错误应包含 %q,实际: %v", c.want, err)
			}
		})
	}
}

// 3. .node 一律拒绝:依赖直接引用、传递引用、用户源码相对引用三条路都堵。
func TestDepsNativeRejected(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
	}{
		{
			name: "依赖直接引用",
			files: map[string]string{
				"script.ts":                                       `import x from "nativey"; export function main() { return x; }`,
				"package.json":                                    `{"dependencies":{"nativey":"1.0.0"}}`,
				"node_modules/nativey/package.json":               `{"name":"nativey","version":"1.0.0","main":"index.js"}`,
				"node_modules/nativey/index.js":                   `module.exports = require("./build/Release/nativey.node");`,
				"node_modules/nativey/build/Release/nativey.node": "not a real addon",
			},
		},
		{
			name: "传递引用",
			files: map[string]string{
				"script.ts":                         `import { x } from "wrapper"; export function main() { return x; }`,
				"package.json":                      `{"dependencies":{"wrapper":"1.0.0"}}`,
				"node_modules/wrapper/package.json": `{"name":"wrapper","version":"1.0.0","type":"module","main":"index.js"}`,
				"node_modules/wrapper/index.js":     `import nativey from "nativey"; export const x = nativey;`,
				"node_modules/nativey/package.json": `{"name":"nativey","version":"1.0.0","main":"index.js"}`,
				"node_modules/nativey/index.js":     `module.exports = require("./nativey.node");`,
				"node_modules/nativey/nativey.node": "not a real addon",
			},
		},
		{
			name: "用户源码相对引用",
			files: map[string]string{
				"script.ts":  `import x from "./addon.node"; export function main() { return x; }`,
				"addon.node": "not a real addon",
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := writeTree(t, c.files)
			_, err := mmnode.Run(context.Background(), mmnode.Options{Root: root, Entry: "script.ts"})
			if err == nil {
				t.Fatalf(".node 应当被拒绝")
			}
			if !strings.Contains(err.Error(), ".node") {
				t.Fatalf("错误应指出 .node,实际: %v", err)
			}
		})
	}
}

// 4. 裸内置名(path、fs/promises)是宿主模块,不是第三方依赖:
// 不要求 package.json 声明,行为与 node: 前缀一致。
func TestBareBuiltinStillWorks(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts": `
import path from "path";
import { readFile } from "fs/promises";
export function main() {
  console.log("sep=" + (path.sep !== "") + " rf=" + typeof readFile);
  return 0;
}
`,
	})
	out := &capture{}
	res, err := mmnode.Run(context.Background(), mmnode.Options{
		Root: root, Entry: "script.ts", Print: out.print,
	})
	if err != nil {
		t.Fatalf("裸内置名运行失败: %v", err)
	}
	if res.ExitCode != 0 || !strings.Contains(out.text(), "sep=true rf=function") {
		t.Fatalf("结果不对: code=%d out=%q", res.ExitCode, out.text())
	}
}

// 5. 缓存 key 跟随依赖 bundle:同版本内容被换掉,缓存不能把旧产物端回来。
func TestDepsCacheKeyFollowsBundle(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts":                      `import { x } from "tiny"; export function main() { return x; }`,
		"package.json":                   `{"dependencies":{"tiny":"1.0.0"}}`,
		"node_modules/tiny/package.json": `{"name":"tiny","version":"1.0.0","type":"module","main":"index.js"}`,
		"node_modules/tiny/index.js":     `export const x = 1;`,
	})
	opts := mmnode.Options{Root: root, Entry: "script.ts", Cache: true}
	first, _, err := mmnode.BuildArtifact(opts)
	if err != nil {
		t.Fatalf("首次构建失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "node_modules", "tiny", "index.js"),
		[]byte(`export const x = 2;`), 0o644); err != nil {
		t.Fatal(err)
	}
	second, _, err := mmnode.BuildArtifact(opts)
	if err != nil {
		t.Fatalf("二次构建失败: %v", err)
	}
	if first.Digest == second.Digest {
		t.Fatalf("依赖内容变化后 digest 应变化(缓存 key 含依赖 digest)")
	}
	if len(second.Deps) != 1 || !strings.Contains(second.Files[second.Deps[0].File], "x = 2") {
		t.Fatalf("二次产物应含新 bundle: %+v", second.Deps)
	}
}
