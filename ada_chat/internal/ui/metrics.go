package ui

import "ada_chat/internal/design"

// 包内别名:让 200 多处布局调用点使用命名基线,同时避免每个文件都 import design。
const (
	fontCaption = design.FontCaption   // 12:元信息、说明、错误、快捷键
	fontLabel   = design.FontLabel     // 13:导航、侧栏行、字段名
	fontBody    = design.FontBody      // 14:正文、输入框
	fontTitle   = design.FontTitle     // 16:卡片/区块标题
	fontHeading = design.FontHeading   // 18:分组标题
	fontPage    = design.FontPageTitle // 22:设置页右栏标题

	spaceXS  = design.SpaceXS  // 2
	spaceSM  = design.SpaceSM  // 4
	spaceMD  = design.SpaceMD  // 6
	spaceLG  = design.SpaceLG  // 8
	space10  = design.Space10  // 10
	spaceXL  = design.SpaceXL  // 12
	space2XL = design.Space2XL // 16
	space20  = design.Space20  // 20
	space3XL = design.Space3XL // 24
	space4XL = design.Space4XL // 32

	radiusSmall   = design.RadiusSmall   // 6
	radiusControl = design.RadiusControl // 8
	radiusCard    = design.RadiusCard    // 12
)
