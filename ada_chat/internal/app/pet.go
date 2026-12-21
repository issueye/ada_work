package app

import (
	"fmt"
	"strings"
)

// 宠物形象（pet-buddy 插件）的持久化偏好。
//
// 形象 id 是稳定契约：组件里图标/名称的映射在插件侧，这里只负责校验、归一与
// 写入 Prefs（config.json），让主窗口宠物、桌面宠物窗口与重启后保持一致。

// DefaultPetStyle 是未选择或旧配置缺省时的宠物形象。
const DefaultPetStyle = "cat"

// petStyles 是允许的宠物形象 id；新增形象时同步插件组件与这里。
var petStyles = map[string]bool{
	"cat":    true, // 小猫
	"dog":    true, // 小狗
	"rabbit": true, // 小兔
	"bird":   true, // 小鸟
	"fish":   true, // 小鱼
	"turtle": true, // 小龟
}

// ValidPetStyle 报告 style 是否是已知的宠物形象 id。
func ValidPetStyle(style string) bool {
	return petStyles[strings.TrimSpace(style)]
}

// CurrentPetStyle 返回当前生效的宠物形象；未设置或值非法时回落默认小猫。
func (a *App) CurrentPetStyle() string {
	if a != nil {
		if s := strings.TrimSpace(a.Prefs.PetStyle); petStyles[s] {
			return s
		}
	}
	return DefaultPetStyle
}

// SetPetStyle 切换宠物形象并写入偏好文件；未知形象返回错误，保存失败回滚内存值。
func (a *App) SetPetStyle(style string) error {
	if a == nil {
		return fmt.Errorf("应用尚未初始化")
	}
	style = strings.TrimSpace(style)
	if !petStyles[style] {
		return fmt.Errorf("未知的宠物形象 %q", style)
	}
	if a.CurrentPetStyle() == style && a.Prefs.PetStyle == style {
		return nil
	}
	old := a.Prefs.PetStyle
	a.Prefs.PetStyle = style
	if err := a.SavePrefs(); err != nil {
		a.Prefs.PetStyle = old
		return err
	}
	return nil
}
