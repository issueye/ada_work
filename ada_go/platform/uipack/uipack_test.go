package uipack_test

import (
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/install"
	"github.com/issueye/ada_go_v2/platform/uipack"
	"github.com/issueye/ada_plugin"
)

func writePlugin(t *testing.T, manifest string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	all := map[string]string{"plugin.json": manifest}
	for k, v := range files {
		all[k] = v
	}
	for rel, content := range all {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const demoManifest = `{
  "id": "demo-ui", "version": "0.1.0", "kind": "ui",
  "inject": {"required": []},
  "caps": ["ui"],
  "ui": {
    "apiVersion": 2, "dir": "ui", "entry": "Card",
    "components": ["Card", "Row"],
    "slots": [{"slot": "page.main", "component": "Card"}],
    "capabilities": ["host.todo.get"]
  }
}`

var demoFiles = map[string]string{
	"ui/Card.tsx": `import { Column, Text, reactive } from "mygo/ui";
import { host } from "mygo/go";
import { label } from "./shared";
export default function Card() {
  const state = reactive({ title: label });
  host.dispatch("host.todo.get", {}).then((r: any) => { state.title = String(r?.title ?? label); });
  return <Column><Text>{state.title}</Text></Column>;
}
`,
	"ui/Row.tsx": `import { Row, Text } from "mygo/ui";
export default function RowCard(props: any) {
  return <Row><Text>{String(props?.title ?? "")}</Text></Row>;
}
`,
	"ui/shared.ts": "export const label = \"待办\";\n",
}

// 打包产出 format 3 产物并回写 ui.digest;签名后 install.VerifyDir
// 以 RequireSignature 验签通过(与安装同一口径)。
func TestPackAndSign(t *testing.T) {
	dir := writePlugin(t, demoManifest, demoFiles)
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := uipack.Pack(dir, uipack.Options{SignKey: priv, KeyID: "demo-key", WriteTypes: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Digest == "" || !res.Signed || res.Payload == "" {
		t.Fatalf("打包结果不完整:%+v", res)
	}
	if len(res.Components) != 2 || res.Components[0].Name != "Card" {
		t.Fatalf("组件表不对:%+v", res.Components)
	}
	artifact, err := ada_plugin.Verify(filepath.Join(dir, "ui"))
	if err != nil {
		t.Fatal(err)
	}
	if artifact.Format != 3 || artifact.Digest != res.Digest {
		t.Fatalf("产物不对:%+v", artifact)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"digest": "`+res.Digest+`"`) {
		t.Fatalf("ui.digest 未回写:\n%s", raw)
	}
	types, err := os.ReadFile(filepath.Join(dir, "ui", uipack.TypesName))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`declare module "mygo/ui"`, `declare module "mygo/go"`, `"host.todo.get"`, "export function AlertDialog"} {
		if !strings.Contains(string(types), want) {
			t.Fatalf("d.ts 应含 %q", want)
		}
	}
	info, err := install.VerifyDir(dir, install.Options{
		RequireSignature: true,
		Keys:             map[string]install.Key{"demo-key": {Public: pub, Trust: caps.TrustVerified}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !info.Signed || info.Digest != res.Payload {
		t.Fatalf("验签结果不对:%+v", info)
	}
	// 重打包(已有产物+签名)应幂等成功并刷新签名。
	if _, err := uipack.Pack(dir, uipack.Options{SignKey: priv, KeyID: "demo-key"}); err != nil {
		t.Fatalf("重打包失败:%v", err)
	}
}

// 旧 ada_t 语法与未声明能力在打包期报错,不产出半成品。
func TestPackRefusesLegacyAndUndeclared(t *testing.T) {
	legacy := writePlugin(t, demoManifest, map[string]string{
		"ui/Card.tsx": "import { reactive } from 'ada:surface';\nexport default { setup(props, ctx) { return {} } }\nexport const template = (<Column a-if=\"x\" />);\n",
		"ui/Row.tsx":  demoFiles["ui/Row.tsx"],
	})
	if _, err := uipack.Pack(legacy, uipack.Options{}); err == nil ||
		!strings.Contains(err.Error(), "旧 ada_t") {
		t.Fatalf("旧语法应报错,得到 %v", err)
	}
	if _, err := os.Stat(filepath.Join(legacy, "ui", ada_plugin.BundleName)); !os.IsNotExist(err) {
		t.Fatal("扫描失败不应产出 bundle")
	}

	undeclared := writePlugin(t, demoManifest, map[string]string{
		"ui/Card.tsx": `import { Text } from "mygo/ui";
import { host } from "mygo/go";
export default function Card() {
  host.dispatch("host.secret.read");
  return <Text>hi</Text>;
}
`,
		"ui/Row.tsx": demoFiles["ui/Row.tsx"],
	})
	if _, err := uipack.Pack(undeclared, uipack.Options{}); err == nil ||
		!strings.Contains(err.Error(), "host.secret.read") {
		t.Fatalf("未声明能力应报错,得到 %v", err)
	}
}

// 私钥解析:base64 seed 与非法输入。
func TestParsePrivateKey(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	seed := base64.StdEncoding.EncodeToString(priv.Seed())
	got, err := uipack.ParsePrivateKey([]byte(seed + "\n"))
	if err != nil || !got.Equal(priv) {
		t.Fatalf("seed 解析不对:%v", err)
	}
	if _, err := uipack.ParsePrivateKey([]byte("not-a-key")); err == nil {
		t.Fatal("非法私钥应报错")
	}
}
