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

// settingsControlWidth 是常规设置右栏的控件列宽。常规设置左栏更宽(多出分组与
// 搜索框),控件列比独立弹窗收紧,让「标题 + 可见副标题」保持足够宽度。
const settingsControlWidth float32 = 300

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

// settingsField 是常规设置的字段行：左边是标题与常驻副标题，右边是控件，
// 行底用 1px 分隔线（参考搜索型设置窗口的表单布局）。与 hintField 不同，
// 副作用说明直接可见，不再藏在「查看说明」tooltip 里。
//
// 仍委托 form.Field 渲染控件与校验错误，保留 SetError/字段注册等行为；它
// 自带的上下内边距形成行高，分隔线画在整行底部。
func settingsField(c *mui.Context, f *form.Form[app.Prefs], name, label, desc string, value any, control func()) {
	tk := theme.TokensOf(c)
	mui.Row(c).Key("settingsfield-"+name).AlignItems(mui.Center).AlignSelf(mui.Stretch).
		Gap(space2XL).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
		mui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(spaceSM).Children(func() {
			mui.Text(c, label).FontSize(fontBody).FontWeight(500).TextColor(tk.Text)
			if desc != "" {
				mui.Text(c, desc).FontSize(fontCaption).LineHeight(1.44).TextColor(tk.TextDescription)
			}
		})
		mui.Column(c).Width(settingsControlWidth).MaxWidthPercent(54).Shrink(0).Children(func() {
			form.Field(c, f, form.FieldProps{Name: name, Value: value}, control)
		})
	})
}

// settingsFieldRow 是 settingsField 的无表单版本：用于供应商草稿这类不走
// form.Form 的数据。标题与常驻副标题放左边，控件放右侧固定列，行底同样用
// 1px 细分隔线；保证供应商页和常规设置看起来是同一套字段行。
func settingsFieldRow(c *mui.Context, label, desc string, required bool, control func()) mui.Element {
	return settingsFieldRowSized(c, label, desc, required, space2XL, control)
}

// settingsFieldRowSized 让弹窗等较紧的字段组可以用略小的纵向留白；两栏结构、
// 控件列宽和分隔线仍与常规设置的字段行完全相同。
func settingsFieldRowSized(c *mui.Context, label, desc string, required bool, padY float32, control func()) mui.Element {
	tk := theme.TokensOf(c)
	return mui.Row(c).AlignItems(mui.Center).AlignSelf(mui.Stretch).Gap(space2XL).
		BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
		mui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(spaceSM).Children(func() {
			mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
				mui.Text(c, label).FontSize(fontBody).FontWeight(500).TextColor(tk.Text)
				if required {
					mui.Text(c, "*").FontSize(fontBody).TextColor(tk.Error)
				}
			})
			if desc != "" {
				mui.Text(c, desc).FontSize(fontCaption).LineHeight(1.44).TextColor(tk.TextDescription)
			}
		})
		mui.Column(c).Width(settingsControlWidth).MaxWidthPercent(54).Shrink(0).PaddingY(padY).
			Children(control)
	})
}

// settingsActionRow 是没有表单绑定的设置行（按钮、立即执行等）：左边标题 +
// 可见说明，右边按钮；与 settingsField 使用同一套列宽和分隔线。
func settingsActionRow(c *mui.Context, label, desc string, control func()) {
	tk := theme.TokensOf(c)
	mui.Row(c).AlignItems(mui.Center).AlignSelf(mui.Stretch).Gap(space2XL).
		BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
		mui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(spaceSM).Children(func() {
			mui.Text(c, label).FontSize(fontBody).FontWeight(500).TextColor(tk.Text)
			if desc != "" {
				mui.Text(c, desc).FontSize(fontCaption).LineHeight(1.44).TextColor(tk.TextDescription)
			}
		})
		mui.Row(c).Width(settingsControlWidth).MaxWidthPercent(54).Shrink(0).Justify(mui.End).
			AlignItems(mui.Center).Children(control)
	})
}
