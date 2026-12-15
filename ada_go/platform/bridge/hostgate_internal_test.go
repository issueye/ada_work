package bridge

// 白名单完备性:jsrt.Host 的每个导出字段都必须被 hostFieldNamespace 或
// hostAlwaysFields 覆盖,否则新加的宿主能力会默认逃过 host 白名单。

import (
	"reflect"
	"testing"

	"github.com/issueye/ada_jsrt/jsrt"
)

func TestHostGateCoversHostFields(t *testing.T) {
	typ := reflect.TypeOf(jsrt.Host{})
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if !f.IsExported() {
			continue
		}
		if hostAlwaysFields[f.Name] {
			continue
		}
		if _, ok := hostFieldNamespace[f.Name]; !ok {
			t.Errorf("jsrt.Host.%s 未归类到 host 命名空间白名单(hostgate.go);新增宿主能力必须声明属于哪个命名空间", f.Name)
		}
	}
}
