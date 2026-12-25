package hostrpc

// 对外 API 文档覆盖率门禁(批 H5):plugin.activate 是 ada:host.invoke
// 的反向方法,但执行方是机器人进程自己(同进程拦截),不在桌面
// hello 登记表(ada_chat/internal/bot)里——纳入登记会让 hello 向
// agent 误声明一个桌面扩展、且要求桌面注册 handler,与拦截语义
// 冲突。故它单独在这里断言:方法名必须出现在技能 host-methods.md。
// hello 登记表其余方法的门禁在 ada_chat/internal/bot。

import (
	"os"
	"strings"
	"testing"
)

func TestPluginActivateDocumented(t *testing.T) {
	const ref = "../../../plugins/tool/plugin-helper/skills/plugin-authoring/references/host-methods.md"
	raw, err := os.ReadFile(ref)
	if err != nil {
		t.Fatalf("读文档 %s 失败: %v(文档被移动时同步改本门禁的路径)", ref, err)
	}
	if !strings.Contains(string(raw), MethodPluginActivate) {
		t.Errorf("反向方法 %q 未出现在技能 host-methods.md,请在 %s 补一节(参数/返回/为何不要直调)",
			MethodPluginActivate, ref)
	}
}
