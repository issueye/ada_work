package cli

// 端到端:源码里的 bot-helper 清单声明了技能,展开后能读到真实文件。
// 这条守住「清单写的 ${PLUGIN_PATH} 与磁盘布局对得上」——
// 声明和文件对不上时,前面所有单元测试都不会红。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/plugin"
)

func TestBotHelperShipsBotGuideSkill(t *testing.T) {
	m, err := plugin.Load("../../../plugins/tool/bot-helper")
	if err != nil {
		t.Fatalf("读取 bot-helper 清单失败: %v", err)
	}
	if len(m.Skills) == 0 {
		t.Fatal("bot-helper 应声明自带技能")
	}
	var found bool
	for _, s := range m.Skills {
		if !strings.Contains(s.Name, "机器人") {
			continue
		}
		abs, err := s.ResolvePath(m.Dir)
		if err != nil {
			t.Fatalf("展开技能路径失败: %v", err)
		}
		if !filepath.IsAbs(abs) {
			t.Fatalf("展开后应是绝对路径: %q", abs)
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			t.Fatalf("技能文件应真实存在(%s): %v", abs, err)
		}
		body := string(data)
		// 说明书必须讲清「先查模板再用 key」这条流程。
		for _, want := range []string{"bot_template_list", "template="} {
			if !strings.Contains(body, want) {
				t.Fatalf("说明书缺少 %q:\n%s", want, body)
			}
		}
		found = true
	}
	if !found {
		t.Fatalf("没找到机器人说明书技能: %+v", m.Skills)
	}
}
