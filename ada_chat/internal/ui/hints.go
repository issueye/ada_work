package ui

// 标注/副标题收敛为「感叹号图标 + tooltip」(批 E 第五轮真
// 保留式):设置项、表单字段里原先有一行 12px 的灰色说明文字,
// 选项一多整页像文档。现在标签旁只留一枚 CircleAlert 图标:
// 鼠标悬停或键盘聚焦时展示完整说明;读屏通过 tooltip 的
// Description 读出同一段文本。错误/警告等需要立刻看到的状态
// 仍用可见文字,不藏进 tooltip。旧 mui 字段行/控件列无调用方,
// 已整删;retained 对应件在 rkit(FieldRow/HintTip)。

import (
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/ui/rkit"
)

// formDialogWidth 是机器人新建、编辑弹窗的宽度。与设置页使用
// 相同的标题、字段行和底部动作区，避免同类表单弹窗在屏幕上
// 忽宽忽窄。
const formDialogWidth float32 = 880

type hintSnapshot struct {
	Text string
}

type hintBridge struct {
	*rkit.Bridge[hintSnapshot]
}

func (u *UI) hintBridge() *hintBridge {
	if u.hintRetained == nil {
		u.hintRetained = &hintBridge{Bridge: rkit.NewBridge[hintSnapshot]()}
	}
	return u.hintRetained
}

// hintTipRetained 在当前位置放一枚可悬停/聚焦的感叹号提示
// 图标(mui 帧入口:折算文案快照推送,retained 子树挂载)。
func (u *UI) hintTipRetained(c *mui.Context, tk *theme.Tokens, text string) {
	if text == "" {
		return
	}
	br := u.hintBridge()
	br.Push(&hintSnapshot{Text: text}, tk)
	mui.Custom(c, "hint-tip-retained", func() {
		br.Builds++
		ui.DynamicOn(func() string {
			if v := br.Snap.Get(); v != nil {
				return v.Text
			}
			return ""
		}, func(text string) {
			rkit.HintTip(br.Tk, text)
		})
	}).Size(18, 18).Shrink(0)
}
