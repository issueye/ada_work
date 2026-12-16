package ui

// 标注/副标题收敛为「感叹号图标 + tooltip」。
//
// 设置项、表单字段里原先有一行 12px 的灰色说明文字，选项一多整页像文档。
// 现在标签旁只留一枚 CircleAlert 图标:鼠标悬停或键盘聚焦时由 overlay.Tooltip
// 展示完整说明;读屏通过 Tooltip 的 Description 读出同一段文本。错误/警告等
// 需要立刻看到的状态仍用可见文字,不藏进 tooltip。

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/form"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
)

// settingControlWidth 是类 macOS 设置行的右侧控件区宽度上限;窄弹窗(如 560 宽的
// Agent 弹窗)用 MaxWidthPercent 自动收窄,不挤压左侧标题。
const settingControlWidth float32 = 400

// settingControlColumn 是设置行右侧的控件列。
func settingControlColumn(c *mui.Context, control func()) mui.Element {
	return mui.Column(c).Width(settingControlWidth).MaxWidthPercent(62).Shrink(1).Children(control)
}

// settingRow 画一行「标题在左、控件在右」的类 macOS 设置项:
// 左边是标题 + 可选的感叹号 tooltip 图标,右边是固定上限宽度的控件列,中间用
// Spacer 把控件推到行尾。用于不走 form.Field 的自定义设置行(团队对话框、开关等)。
func settingRow(c *mui.Context, tk *theme.Tokens, label, hint string, required bool, control func()) {
	mui.Row(c).AlignItems(mui.Center).AlignSelf(mui.Stretch).PaddingY(spaceMD).Children(func() {
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Shrink(0).Children(func() {
			mui.Text(c, label).FontSize(fontBody).FontWeight(500).TextColor(tk.Text)
			if required {
				mui.Text(c, "*").FontSize(fontBody).TextColor(tk.Error)
			}
			hintTip(c, tk, hint)
		})
		mui.Spacer(c)
		settingControlColumn(c, control)
	})
}

// settingControlEnd 让右侧控件靠行尾对齐(开关类控件在 macOS 设置里贴右)。
func settingControlEnd(c *mui.Context, control func()) {
	mui.Row(c).FillWidth().Justify(mui.End).AlignItems(mui.Center).Children(control)
}

// hintTip 在当前位置放一枚可悬停/聚焦的感叹号提示图标。
func hintTip(c *mui.Context, tk *theme.Tokens, text string) {
	if text == "" {
		return
	}
	b := mui.ButtonBase(c).Label("查看说明").Size(18, 18).Center().Radius(9).
		Cursor(mui.CursorPointer)
	if b.Hovered() {
		b.Background(tk.FillTertiary)
	}
	b.Children(func() {
		mui.Icon(c, lucide.CircleAlert()).FontSize(14).TextColor(tk.TextTertiary)
	})
	overlay.Tooltip(c, b, text, overlay.TooltipProps{})
}

// hintField 是带 tooltip 说明的类 macOS 设置字段:标题与感叹号图标在左,控件在右。
//
// 仍委托 form.Field 渲染控件与校验错误,保留 SetError/字段注册等行为;form.Field
// 自带 16px 上下内边距,在右侧控件列里自然形成行高。
func hintField(c *mui.Context, f *form.Form[app.Prefs], name, label, hint string, value any, control func()) {
	tk := theme.TokensOf(c)
	mui.Row(c).Key("hintfield-" + name).AlignItems(mui.Center).AlignSelf(mui.Stretch).Children(func() {
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
			mui.Text(c, label).FontSize(fontBody).FontWeight(500).TextColor(tk.Text)
			hintTip(c, tk, hint)
		})
		mui.Spacer(c)
		settingControlColumn(c, func() {
			form.Field(c, f, form.FieldProps{Name: name, Value: value}, control)
		})
	})
}
