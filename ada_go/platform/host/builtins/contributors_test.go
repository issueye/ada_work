package builtins_test

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/hostmod"
)

// TestContributorsGeneratedUpToDate:贡献者发现生成物必须与
// plugins/seam/*/hostmod 目录扫描一致——新增贡献者包漏跑
// go generate 时变红,而不是运行时静默少一个宿主模块。
func TestContributorsGeneratedUpToDate(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	dirs, err := filepath.Glob(filepath.Join(root, "plugins/seam/*/hostmod"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"github.com/issueye/ada_go_v2/platform/sched"}
	for _, dir := range dirs {
		rel, err := filepath.Rel(root, dir)
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, "github.com/issueye/ada_go_v2/"+filepath.ToSlash(rel))
	}
	sort.Strings(want)

	data, err := os.ReadFile("contributors_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range regexp.MustCompile(`_ "([^"]+)"`).FindAllStringSubmatch(string(data), -1) {
		got = append(got, m[1])
	}
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("contributors_gen.go 与贡献者目录不一致,请跑 go generate ./platform/host/builtins/...\n生成物: %v\n目录:   %v", got, want)
	}
}

// TestContributorsSelfRegistered:组合根拉入的贡献者已全部自注册,
// DefaultRegistry 命名空间与自注册前一致(行为等价)。
func TestContributorsSelfRegistered(t *testing.T) {
	got := strings.Join(hostmod.DefaultRegistry().Namespaces(), ",")
	want := "ask,brief,env,fs,host,jobs,llm,plan,prompt,sched,secrets,session,shell,subagent,tools,workspace"
	if got != want {
		t.Fatalf("自注册后命名空间应与清单时代一致:\n实际 %s\n期望 %s", got, want)
	}
}
