package ui_test

import mui "github.com/egoist/mygo/ui"

// hasSendButton 报告当前帧是否画出了对话输入框的发送按钮。输入框底部的
// 「本机运行」标签已移除,测试统一用带可访问名称的「发送」按钮判断输入框
// 是否存在,避免把关注点绑在装饰文案上。
func hasSendButton(tt *mui.Tester) bool {
	_, ok := tt.Find("发送")
	return ok
}
