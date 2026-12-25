package app

// 插件健康 app 门面:引擎未接/不支持时明示错误,不给空清单冒充健康。

import "testing"

func TestPluginHealthWithoutEngine(t *testing.T) {
	a := &App{}
	if _, err := a.PluginHealth(1); err == nil {
		t.Fatal("引擎未接应明示错误")
	}
}
