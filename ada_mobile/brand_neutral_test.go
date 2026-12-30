package main

import (
	"testing"

	s "github.com/egoist/mygo/style"
)

// UED 批5:移动端头部暖纸跟随桌面灰阶——头部色带与内容
// 令牌同灰阶值,不再暖砂/深墨褐(回退只还原 brandHeader*)。
func TestBrandHeaderNeutralGrayscale(t *testing.T) {
	light, dark := brandTokens(false), brandTokens(true)
	if want := s.LightDark(light.Background, dark.Surface); brandHeaderBg != want {
		t.Fatalf("头部底应跟随灰阶: %v vs %v", brandHeaderBg, want)
	}
	if want := s.LightDark(light.Foreground, dark.Foreground); brandHeaderFg != want {
		t.Fatalf("头部前景应跟随灰阶文字: %v vs %v", brandHeaderFg, want)
	}
	if want := s.LightDark(light.Border, dark.Border); brandHeaderBorder != want {
		t.Fatalf("头部边框应跟随发丝线: %v vs %v", brandHeaderBorder, want)
	}
}
