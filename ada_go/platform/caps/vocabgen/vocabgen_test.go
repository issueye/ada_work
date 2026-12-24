package vocabgen_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/caps/vocabgen"
)

func writeDecl(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// 声明冲突/非法必须报错,不静默合并;合法声明确定性生成。
func TestGenerateConflicts(t *testing.T) {
	root := t.TempDir()
	writeDecl(t, root, "a/vocab.json", `{"hostNamespaces":["fs"]}`)
	writeDecl(t, root, "b/vocab.json", `{"hostNamespaces":["fs"]}`)
	if _, err := vocabgen.Generate(root); err == nil || !strings.Contains(err.Error(), "重复声明") {
		t.Fatalf("host 命名空间重复声明应报错: %v", err)
	}

	root = t.TempDir()
	writeDecl(t, root, "a/vocab.json",
		`{"hostNamespaces":["fs"],"caps":[{"namespace":"fs","forms":["fs.read"],"host":["nope"],"minTrust":"verified"}]}`)
	if _, err := vocabgen.Generate(root); err == nil || !strings.Contains(err.Error(), "未声明的 host") {
		t.Fatalf("映射到未声明 host 应报错: %v", err)
	}

	root = t.TempDir()
	writeDecl(t, root, "a/vocab.json",
		`{"hostNamespaces":["fs"],"caps":[{"namespace":"fs","forms":["fs.*"],"host":["fs"],"minTrust":"verified"}]}`)
	if _, err := vocabgen.Generate(root); err == nil || !strings.Contains(err.Error(), "free") {
		t.Fatalf("自由形态缺 free 声明应报错: %v", err)
	}

	root = t.TempDir()
	writeDecl(t, root, "a/vocab.json",
		`{"hostNamespaces":["fs"],"caps":[{"namespace":"fs","forms":["fs.read"],"host":["fs"],"minTrust":"verified"}]}`)
	out1, err := vocabgen.Generate(root)
	if err != nil {
		t.Fatal(err)
	}
	out2, err := vocabgen.Generate(root)
	if err != nil || string(out1) != string(out2) {
		t.Fatalf("生成应确定性: %v", err)
	}
}
