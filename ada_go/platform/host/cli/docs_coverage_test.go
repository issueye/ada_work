package cli_test

// 对外 API 文档覆盖率门禁(批 H5):ada 的每个子命令必须出现在
// docs/plugin-api-reference.md。子命令从 cli.go 的分发 switch
// 静态抽取;新增命令先补参考页(签名/示例/判读),再加 case。

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestAdaSubcommandsDocumented(t *testing.T) {
	const ref = "../../../docs/plugin-api-reference.md"
	raw, err := os.ReadFile(ref)
	if err != nil {
		t.Fatalf("读文档 %s 失败: %v(文档被移动时同步改本门禁的路径)", ref, err)
	}
	doc := string(raw)
	src, err := os.ReadFile("cli.go")
	if err != nil {
		t.Fatalf("读 cli.go 失败: %v", err)
	}
	// 只抽 RunWithIO 分发 switch 里的 case,避免误抽文件后段的
	// 其它 switch(参数解析等)。
	body := string(src)
	start := strings.Index(body, "switch args[0] {")
	end := strings.Index(body, "func usage(")
	if start < 0 || end < 0 || end < start {
		t.Fatalf("cli.go 分发 switch 抽取异常:start=%d end=%d,分发形态可能已变,请同步更新本门禁", start, end)
	}
	cmds := regexp.MustCompile(`case "([a-z][a-z-]*)":`).FindAllStringSubmatch(body[start:end], -1)
	if len(cmds) < 19 {
		t.Fatalf("ada 子命令抽取异常:只抽到 %d 个,抽取口径可能已失效", len(cmds))
	}
	for _, m := range cmds {
		if !strings.Contains(doc, "ada "+m[1]) {
			t.Errorf("ada 子命令 %q 未出现在 %s,请在参考页补一节(签名/示例/输出判读)", m[1], ref)
		}
	}
}
