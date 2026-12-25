package cli

// 安装同意的绕过路径回归:权限不止 caps 一类——host 命名空间
// (shell/secrets)、hostMethods、ui.capabilities 与 assets 同样必须经 consent,
// 无 caps 不再直接放行;五类全空才免同意。

import (
	"bytes"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/install"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_plugin"
)

func consentInfo(m *plugin.Manifest) *install.Info {
	return &install.Info{ID: m.ID, Version: m.Version, Kind: m.Kind, Manifest: m}
}

func TestConsentCoversAllPermissions(t *testing.T) {
	cases := []struct {
		name     string
		manifest *plugin.Manifest
		wantShow string
	}{
		{"只有 caps", &plugin.Manifest{ID: "a", Version: "0.1.0", Kind: "go", Caps: []string{"fs.read"}}, "能力: fs.read"},
		{"无 caps 有 host shell", &plugin.Manifest{ID: "b", Version: "0.1.0", Kind: "ts", Host: []string{"shell"}}, "宿主命名空间: shell"},
		{"无 caps 有 host secrets", &plugin.Manifest{ID: "c", Version: "0.1.0", Kind: "ts", Host: []string{"secrets"}}, "宿主命名空间: secrets"},
		{"host 通配", &plugin.Manifest{ID: "d", Version: "0.1.0", Kind: "ts", Host: []string{"*"}}, "宿主命名空间: *"},
		{"只有 hostMethods", &plugin.Manifest{ID: "f", Version: "0.1.0", Kind: "ts", Host: []string{"host"},
			HostMethods: []string{"memory.*", "bot.send"}}, "宿主反向方法: memory.*, bot.send"},
		{"只有 ui.capabilities", &plugin.Manifest{ID: "e", Version: "0.1.0", Kind: "ts",
			UI: &ada_plugin.Spec{Capabilities: []string{"host.bots.list"}}}, "界面能力: host.bots.list"},
		{"只有 assets", &plugin.Manifest{ID: "g", Version: "0.1.0", Kind: "ts",
			Assets: []ada_plugin.Asset{{Name: "model", URL: "https://cdn.example.com/m.bin",
				SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				Size:   1234567, Path: "assets/m.bin"}}},
			"model: 1234567 字节,来源 cdn.example.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			if err := consent(consentInfo(tc.manifest), false, &out, &errOut); err == nil {
				t.Fatalf("未确认应拒绝安装,输出:\n%s", out.String())
			}
			if !strings.Contains(out.String(), tc.wantShow) {
				t.Fatalf("拒绝前应展示全部权限,缺 %q:\n%s", tc.wantShow, out.String())
			}
			// 五类权限都要出现在展示里(空类写「(无)」),不藏匿任何一类。
			for _, label := range []string{"能力:", "宿主命名空间:", "宿主反向方法:", "界面能力:", "资产下载:"} {
				if !strings.Contains(out.String(), label) {
					t.Fatalf("展示缺 %q:\n%s", label, out.String())
				}
			}
			if err := consent(consentInfo(tc.manifest), true, &out, &errOut); err != nil {
				t.Fatalf("-yes 确认后应放行: %v", err)
			}
		})
	}
}

func TestConsentNoPermissionsDirectInstall(t *testing.T) {
	var out, errOut bytes.Buffer
	m := &plugin.Manifest{ID: "plain", Version: "0.1.0", Kind: "ts", Host: []string{}}
	if err := consent(consentInfo(m), false, &out, &errOut); err != nil {
		t.Fatalf("五类权限全空应免同意直接安装: %v", err)
	}
}
