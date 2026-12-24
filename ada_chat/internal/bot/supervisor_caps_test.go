package bot

import (
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/control"

	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
)

// TestAppCapabilitiesKeepsPluginToolsSkillsReadme 守住 RPC 明细转成界面类型时
// 不丢插件的工具、技能与 README.md。
func TestAppCapabilitiesKeepsPluginToolsSkillsReadme(t *testing.T) {
	in := &client.Capabilities{PluginDetails: []control.CapPlugin{{
		ID: "text-helper", Tools: []string{"read_file"}, Readme: "# text-helper\n",
		Skills: []control.CapPluginSkill{{Name: "文本说明", Description: "怎么读写文本"}},
	}}}
	out := appCapabilities(in)
	if out == nil || len(out.PluginDetails) != 1 {
		t.Fatalf("插件明细应保留: %+v", out)
	}
	p := out.PluginDetails[0]
	if len(p.Tools) != 1 || p.Tools[0] != "read_file" ||
		len(p.Skills) != 1 || p.Skills[0].Name != "文本说明" || p.Skills[0].Description != "怎么读写文本" ||
		p.Readme != "# text-helper\n" {
		t.Fatalf("插件工具/技能/README 丢失: %+v", p)
	}
}
