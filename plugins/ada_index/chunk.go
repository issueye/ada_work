package adaindex

import (
	"crypto/sha256"
	"encoding/hex"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strings"
)

// 切块策略：
//   - Go 文件用 go/parser 取函数/类型等声明边界，一声明一块（含 doc
//     注释），超长声明再按行窗口切；package/import 前导单独一块。
//     解析失败回退行窗口。
//   - 其他文本按行窗口（60 行、重叠 10 行）切，附带字节上限，
//     符号名用轻量正则启发式提取（function/def/class 等）。
//
// 块身份 = 路径 + 符号名 + 内容 hash，内容不变则身份不变，
// 改名/移动时可凭内容 hash 复用向量。

const (
	windowLines   = 60 // 行窗口大小
	windowOverlap = 10 // 窗口重叠行数
	maxChunkBytes = 6000
	maxDeclLines  = 100 // Go 声明超过此行数再切窗口
)

// rawChunk 是切块中间结果，之后统一补 TF/向量/hash。
type rawChunk struct {
	line, endLine int
	symbol        string
	text          string
}

// chunkFile 把一个文件内容切成块。path 为相对斜杠路径（判扩展名）。
func chunkFile(path string, content []byte) []rawChunk {
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	// 末尾换行产生的空行不计入行号范围。
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return nil
	}
	if strings.HasSuffix(path, ".go") {
		if chunks, ok := chunkGo(lines, content); ok {
			return chunks
		}
	}
	return chunkWindows(lines, 1, len(lines), "")
}

// chunkWindows 对 lines[start-1:end] 做行窗口切块，行号 1 起。
// symbol 非空时窗口块沿用该符号（超长 Go 声明）；为空时启发式提取。
func chunkWindows(lines []string, start, end int, symbol string) []rawChunk {
	var out []rawChunk
	step := windowLines - windowOverlap
	for s := start; s <= end; s += step {
		e := s + windowLines - 1
		if e > end {
			e = end
		}
		// 字节上限：窗口内逐行累加，超限提前收尾（至少一行）。
		bytes := 0
		ee := s - 1
		for i := s; i <= e; i++ {
			bytes += len(lines[i-1]) + 1
			if bytes > maxChunkBytes && i > s {
				break
			}
			ee = i
		}
		if ee < s {
			ee = s
		}
		text := strings.Join(lines[s-1:ee], "\n")
		if strings.TrimSpace(text) != "" {
			sym := symbol
			if sym == "" {
				sym = guessSymbol(lines[s-1 : ee])
			}
			out = append(out, rawChunk{line: s, endLine: ee, symbol: sym, text: text})
		}
		if ee >= end {
			break
		}
		// 字节截断时下一步从 ee-重叠 处继续，避免跳行。
		if ee < e {
			s = ee - windowOverlap
			if s < start {
				s = start
			}
		}
	}
	return out
}

var symbolPatterns = []*regexp.Regexp{
	regexp.MustCompile(`^\s*(?:export\s+)?(?:async\s+)?function\s+([A-Za-z_$][\w$]*)`),
	regexp.MustCompile(`^\s*(?:export\s+)?(?:abstract\s+)?(?:class|interface|enum|struct|trait|impl)\s+([A-Za-z_$][\w$]*)`),
	regexp.MustCompile(`^\s*(?:pub\s+)?(?:async\s+)?fn\s+([A-Za-z_][\w]*)`),
	regexp.MustCompile(`^\s*(?:async\s+)?def\s+([A-Za-z_][\w]*)`),
	regexp.MustCompile(`^\s*(?:export\s+)?(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*(?:async\s*)?\(?[^)]*\)?\s*=>`),
	regexp.MustCompile(`^\s*func\s+(?:\([^)]*\)\s*)?([A-Za-z_][\w]*)`),
}

// guessSymbol 从窗口前几行启发式提取符号名，提不到返回空串。
func guessSymbol(lines []string) string {
	n := len(lines)
	if n > 8 {
		n = 8
	}
	for _, line := range lines[:n] {
		for _, re := range symbolPatterns {
			if m := re.FindStringSubmatch(line); m != nil {
				return m[1]
			}
		}
	}
	return ""
}

// chunkGo 用 go/parser 按声明切块。ok=false 表示解析失败需回退。
func chunkGo(lines []string, content []byte) ([]rawChunk, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "x.go", content, parser.ParseComments)
	if err != nil {
		return nil, false
	}
	lineOf := func(pos token.Pos) int {
		return fset.Position(pos).Line
	}
	var out []rawChunk
	// 前导块：package + import，至第一个声明前。
	firstDecl := len(lines) + 1
	if len(file.Decls) > 0 {
		firstDecl = lineOf(file.Decls[0].Pos())
		if doc := declDoc(file.Decls[0]); doc != nil {
			firstDecl = lineOf(doc.Pos())
		}
	}
	if firstDecl > 1 {
		end := firstDecl - 1
		for end >= 1 && strings.TrimSpace(lines[end-1]) == "" {
			end--
		}
		if end >= 1 {
			text := strings.Join(lines[:end], "\n")
			if strings.TrimSpace(text) != "" {
				out = append(out, rawChunk{line: 1, endLine: end, text: text})
			}
		}
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			sym := d.Name.Name
			if d.Recv != nil && len(d.Recv.List) > 0 {
				if recv := recvTypeName(d.Recv.List[0].Type); recv != "" {
					sym = recv + "." + sym
				}
			}
			out = append(out, declChunks(lines, lineOf, declStart(d.Doc, d.Pos()), d.End(), sym)...)
		case *ast.GenDecl:
			// import 已在前导块；type/var/const 按 spec 切，符号取首名。
			if d.Tok == token.IMPORT {
				continue
			}
			for _, spec := range d.Specs {
				sym := specName(spec)
				start := spec.Pos()
				if doc := specDoc(spec); doc != nil {
					start = doc.Pos()
				} else if len(d.Specs) == 1 && d.Doc != nil {
					start = d.Doc.Pos()
				}
				out = append(out, declChunks(lines, lineOf, start, spec.End(), sym)...)
			}
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

// declChunks 把一个声明区间变成块：不超限一块，超限按窗口切并沿用符号。
func declChunks(lines []string, lineOf func(token.Pos) int, startPos, endPos token.Pos, symbol string) []rawChunk {
	start, end := lineOf(startPos), lineOf(endPos)
	if start < 1 {
		start = 1
	}
	if end > len(lines) {
		end = len(lines)
	}
	if end < start {
		return nil
	}
	text := strings.Join(lines[start-1:end], "\n")
	if end-start+1 <= maxDeclLines && len(text) <= maxChunkBytes {
		if strings.TrimSpace(text) == "" {
			return nil
		}
		return []rawChunk{{line: start, endLine: end, symbol: symbol, text: text}}
	}
	return chunkWindows(lines, start, end, symbol)
}

func declDoc(decl ast.Decl) *ast.CommentGroup {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		return d.Doc
	case *ast.GenDecl:
		return d.Doc
	}
	return nil
}

func declStart(doc *ast.CommentGroup, pos token.Pos) token.Pos {
	if doc != nil {
		return doc.Pos()
	}
	return pos
}

func specDoc(spec ast.Spec) *ast.CommentGroup {
	switch s := spec.(type) {
	case *ast.TypeSpec:
		return s.Doc
	case *ast.ValueSpec:
		return s.Doc
	}
	return nil
}

func specName(spec ast.Spec) string {
	switch s := spec.(type) {
	case *ast.TypeSpec:
		return s.Name.Name
	case *ast.ValueSpec:
		if len(s.Names) > 0 {
			return s.Names[0].Name
		}
	}
	return ""
}

// recvTypeName 取方法接收者类型名：*Server → Server，List[T] → List。
func recvTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return recvTypeName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return recvTypeName(t.X)
	case *ast.IndexListExpr:
		return recvTypeName(t.X)
	}
	return ""
}

// contentHash 是内容身份 hash（sha256 前 16 位十六进制，足够区分块/文件版本）。
func contentHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:16]
}

func chunkID(path, symbol, hash string) string {
	return path + "\x00" + symbol + "\x00" + hash
}
