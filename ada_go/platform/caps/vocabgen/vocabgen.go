// Package vocabgen 把贡献者声明的词表(vocab.json)聚合生成
// platform/caps 的 vocab_gen.go。
//
// 为什么生成而不是运行时注册:caps 词表要在清单校验期可用,而
// 校验方不一定链接了贡献者包(ada_chat 只 import 清单层、SDK
// 生成器只 import caps)。贡献者在自己包旁放 vocab.json 声明
// host 命名空间与 caps 形态/映射/信任等级,本包扫描全仓声明、
// 校验冲突、确定性生成聚合表入仓;caps 包因此自带完整词表,
// 中心不再手写清单。新增命名空间 = 贡献者加声明 + go generate,
// 门禁测试(caps 包)重跑生成逐字节比对,漂移即变红。
package vocabgen

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// CapDecl 是一条 caps 命名空间声明(与 caps 包生成物同形)。
type CapDecl struct {
	Namespace string              `json:"namespace"`
	Forms     []string            `json:"forms"`
	Free      map[string]string   `json:"free,omitempty"`
	Host      []string            `json:"host"`
	FormHosts map[string][]string `json:"formHosts,omitempty"`
	MinTrust  string              `json:"minTrust"`
	FormTrust map[string]string   `json:"formTrust,omitempty"`
}

// Decl 是一份 vocab.json 声明文件。
type Decl struct {
	HostNamespaces []string  `json:"hostNamespaces,omitempty"`
	Caps           []CapDecl `json:"caps,omitempty"`
}

var trustLevels = map[string]bool{
	"builtin": true, "official": true, "verified": true, "third-party": true,
}

var freeKinds = map[string]bool{"one": true, "many": true, "optional-one": true}

// Generate 扫描 root 下全部 vocab.json,返回 vocab_gen.go 完整字节。
// 跳过 .git 与 testdata;声明冲突/非法直接报错,不静默合并。
func Generate(root string) ([]byte, error) {
	var files []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "testdata" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == "vocab.json" {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	if len(files) == 0 {
		return nil, fmt.Errorf("vocabgen: %s 下没有 vocab.json 声明", root)
	}

	hostOwner := map[string]string{}
	var hosts []string
	capOwner := map[string]string{}
	var caps []CapDecl
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var decl Decl
		dec := json.NewDecoder(strings.NewReader(string(data)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&decl); err != nil {
			return nil, fmt.Errorf("vocabgen: %s 解析失败: %w", file, err)
		}
		rel, _ := filepath.Rel(root, file)
		for _, ns := range decl.HostNamespaces {
			if prev, ok := hostOwner[ns]; ok {
				return nil, fmt.Errorf("vocabgen: host 命名空间 %q 被 %s 与 %s 重复声明", ns, prev, rel)
			}
			hostOwner[ns] = rel
			hosts = append(hosts, ns)
		}
		for _, c := range decl.Caps {
			if prev, ok := capOwner[c.Namespace]; ok {
				return nil, fmt.Errorf("vocabgen: caps 命名空间 %q 被 %s 与 %s 重复声明", c.Namespace, prev, rel)
			}
			capOwner[c.Namespace] = rel
			caps = append(caps, c)
		}
	}
	sort.Strings(hosts)
	sort.Slice(caps, func(i, j int) bool { return caps[i].Namespace < caps[j].Namespace })

	for _, c := range caps {
		if err := validateCap(c, hostOwner); err != nil {
			return nil, err
		}
	}
	return render(hosts, caps), nil
}

func validateCap(c CapDecl, hostOwner map[string]string) error {
	if c.Namespace == "" || len(c.Forms) == 0 {
		return fmt.Errorf("vocabgen: caps 声明缺少 namespace/forms: %+v", c)
	}
	if !trustLevels[c.MinTrust] {
		return fmt.Errorf("vocabgen: caps %q 的 minTrust %q 非法", c.Namespace, c.MinTrust)
	}
	forms := map[string]bool{}
	for _, form := range c.Forms {
		if form != c.Namespace && !strings.HasPrefix(form, c.Namespace+".") {
			return fmt.Errorf("vocabgen: caps %q 的形态 %q 不属于该命名空间", c.Namespace, form)
		}
		if forms[form] {
			return fmt.Errorf("vocabgen: caps %q 的形态 %q 重复", c.Namespace, form)
		}
		forms[form] = true
	}
	for form, kind := range c.Free {
		if !forms[form] || !strings.HasSuffix(form, ".*") {
			return fmt.Errorf("vocabgen: caps %q 的 free 形态 %q 必须在 forms 里且以 .* 结尾", c.Namespace, form)
		}
		if !freeKinds[kind] {
			return fmt.Errorf("vocabgen: caps %q 的 free 形态 %q 类型 %q 非法(one/many/optional-one)", c.Namespace, form, kind)
		}
	}
	for _, form := range c.Forms {
		if strings.HasSuffix(form, ".*") && c.Free[form] == "" {
			return fmt.Errorf("vocabgen: caps %q 的自由形态 %q 必须在 free 里声明段数语义", c.Namespace, form)
		}
	}
	checkHosts := func(where string, list []string) error {
		for _, h := range list {
			if _, ok := hostOwner[h]; !ok {
				return fmt.Errorf("vocabgen: caps %q 的 %s 映射到未声明的 host 命名空间 %q", c.Namespace, where, h)
			}
		}
		return nil
	}
	if err := checkHosts("host", c.Host); err != nil {
		return err
	}
	for prefix, list := range c.FormHosts {
		if prefix != c.Namespace && !strings.HasPrefix(prefix, c.Namespace+".") {
			return fmt.Errorf("vocabgen: caps %q 的 formHosts 前缀 %q 不属于该命名空间", c.Namespace, prefix)
		}
		if err := checkHosts("formHosts["+prefix+"]", list); err != nil {
			return err
		}
	}
	for prefix, trust := range c.FormTrust {
		if !trustLevels[trust] {
			return fmt.Errorf("vocabgen: caps %q 的 formTrust[%q]=%q 非法", c.Namespace, prefix, trust)
		}
	}
	return nil
}

func render(hosts []string, caps []CapDecl) []byte {
	var b strings.Builder
	b.WriteString("// Code generated by scripts/tools/caps-vocab-gen from vocab.json declarations. DO NOT EDIT.\n\n")
	b.WriteString("package caps\n\n")
	b.WriteString("// vocabHostNamespaces 是贡献者声明的 host 白名单命名空间全集(排序)。\n")
	fmt.Fprintf(&b, "var vocabHostNamespaces = []string{%s}\n\n", quotedList(hosts))
	b.WriteString("// vocabCaps 是贡献者声明的 caps 词表(按命名空间排序)。\n")
	b.WriteString("var vocabCaps = []capDecl{\n")
	for _, c := range caps {
		forms := append([]string(nil), c.Forms...)
		sort.Strings(forms)
		// Host 顺序是声明语义(主入口在前),生成时不重排。
		host := c.Host
		fmt.Fprintf(&b, "\t{Namespace: %q, Forms: []string{%s}, Host: []string{%s}, MinTrust: Trust(%q)",
			c.Namespace, quotedList(forms), quotedList(host), c.MinTrust)
		if len(c.Free) > 0 {
			fmt.Fprintf(&b, ", Free: map[string]string{%s}", quotedMap(c.Free))
		}
		if len(c.FormHosts) > 0 {
			keys := sortedKeys(c.FormHosts)
			parts := make([]string, 0, len(keys))
			for _, k := range keys {
				parts = append(parts, fmt.Sprintf("%q: {%s}", k, quotedList(c.FormHosts[k])))
			}
			fmt.Fprintf(&b, ", FormHosts: map[string][]string{%s}", strings.Join(parts, ", "))
		}
		if len(c.FormTrust) > 0 {
			fmt.Fprintf(&b, ", FormTrust: map[string]Trust{%s}", trustMap(c.FormTrust))
		}
		b.WriteString("},\n")
	}
	b.WriteString("}\n")
	return []byte(b.String())
}

func quotedList(list []string) string {
	parts := make([]string, len(list))
	for i, s := range list {
		parts[i] = fmt.Sprintf("%q", s)
	}
	return strings.Join(parts, ", ")
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func quotedMap(m map[string]string) string {
	parts := []string{}
	for _, k := range sortedKeys(m) {
		parts = append(parts, fmt.Sprintf("%q: %q", k, m[k]))
	}
	return strings.Join(parts, ", ")
}

func trustMap(m map[string]string) string {
	parts := []string{}
	for _, k := range sortedKeys(m) {
		parts = append(parts, fmt.Sprintf("%q: Trust(%q)", k, m[k]))
	}
	return strings.Join(parts, ", ")
}
