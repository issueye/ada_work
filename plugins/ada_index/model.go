package adaindex

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Model2Vec 静态向量模型（potion-code-16M-v2 一类）：WordPiece 分词 +
// 查表平均池化 + L2 归一化，纯 Go 无 CGO。实现移植自探针
// ~/workspace/probes/model2vec-go（已与 Python 参考实现对齐：token id
// 全对齐、向量余弦 1.000000）。池化必须剔除 [UNK]，否则中文等词表外
// 内容会把向量拉向 UNK 方向。目标模型维度 256，代码不写死维度。
// 唯一外部依赖 golang.org/x/text（NFD 去重音）。

type vecModel struct {
	vocab map[string]int32
	emb   []float32 // [rows][dim] 行主序
	dim   int
	unk   int32
	id    string // 模型指纹，缓存里据此判断向量是否需重编码
}

// loadVecModel 从模型目录加载 tokenizer.json + model.safetensors。
// 目录或文件不存在返回 errModelMissing（上层映射 model=missing），
// 其余失败为损坏（model=error）。
var errModelMissing = errors.New("模型目录或文件不存在")

func loadVecModel(dir string) (*vecModel, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errModelMissing
	}
	tj, err := os.ReadFile(filepath.Join(dir, "tokenizer.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errModelMissing
		}
		return nil, err
	}
	var tok struct {
		Model struct {
			Vocab map[string]int32 `json:"vocab"`
		} `json:"model"`
	}
	if err := json.Unmarshal(tj, &tok); err != nil {
		return nil, fmt.Errorf("tokenizer.json 解析失败: %w", err)
	}
	if len(tok.Model.Vocab) == 0 {
		return nil, errors.New("tokenizer.json 词表为空")
	}
	unk, ok := tok.Model.Vocab["[UNK]"]
	if !ok {
		return nil, errors.New("tokenizer.json 缺少 [UNK]")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "model.safetensors"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errModelMissing
		}
		return nil, err
	}
	if len(raw) < 8 {
		return nil, errors.New("model.safetensors 过短")
	}
	hlen := binary.LittleEndian.Uint64(raw[:8])
	if hlen > uint64(len(raw)-8) {
		return nil, errors.New("model.safetensors 头长度越界")
	}
	var hdr map[string]struct {
		Dtype   string `json:"dtype"`
		Shape   []int  `json:"shape"`
		Offsets []int  `json:"data_offsets"`
	}
	if err := json.Unmarshal(raw[8:8+hlen], &hdr); err != nil {
		return nil, fmt.Errorf("model.safetensors 头解析失败: %w", err)
	}
	e, ok := hdr["embeddings"]
	if !ok || len(e.Shape) != 2 || len(e.Offsets) != 2 {
		return nil, errors.New("model.safetensors 缺少 embeddings 二维张量")
	}
	rows, dim := e.Shape[0], e.Shape[1]
	if rows <= 0 || dim <= 0 {
		return nil, fmt.Errorf("embeddings 形状非法 %v", e.Shape)
	}
	start, end := e.Offsets[0], e.Offsets[1]
	base := 8 + int(hlen)
	if start < 0 || end < start || base+end > len(raw) {
		return nil, errors.New("embeddings 数据偏移越界")
	}
	data := raw[base+start : base+end]
	var emb []float32
	switch e.Dtype {
	case "F16":
		if len(data) != rows*dim*2 {
			return nil, fmt.Errorf("embeddings 数据长度 %d 与形状 %v 不符", len(data), e.Shape)
		}
		emb = make([]float32, rows*dim)
		for i := range emb {
			emb[i] = f16tof32(binary.LittleEndian.Uint16(data[i*2:]))
		}
	case "F32":
		if len(data) != rows*dim*4 {
			return nil, fmt.Errorf("embeddings 数据长度 %d 与形状 %v 不符", len(data), e.Shape)
		}
		emb = make([]float32, rows*dim)
		for i := range emb {
			emb[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[i*4:]))
		}
	default:
		return nil, fmt.Errorf("embeddings dtype %q 不支持（仅 F16/F32）", e.Dtype)
	}
	for _, id := range tok.Model.Vocab {
		if id < 0 || int(id) >= rows {
			return nil, fmt.Errorf("词表 id %d 超出 embeddings 行数 %d", id, rows)
		}
	}
	// 指纹：词表内容 + 张量形状/体积。换模型即变，缓存据此重编码向量。
	h := sha256.New()
	h.Write(tj)
	fmt.Fprintf(h, "|%d|%d|%d", rows, dim, len(raw))
	id := hex.EncodeToString(h.Sum(nil))[:16]
	return &vecModel{vocab: tok.Model.Vocab, emb: emb, dim: dim, unk: unk, id: id}, nil
}

func f16tof32(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp := int(h>>10) & 0x1f
	frac := uint32(h & 0x3ff)
	switch {
	case exp == 0:
		if frac == 0 {
			return math.Float32frombits(sign)
		}
		// 次正规数：归一化
		e := -14
		for frac&0x400 == 0 {
			frac <<= 1
			e--
		}
		frac &= 0x3ff
		return math.Float32frombits(sign | uint32(e+127)<<23 | frac<<13)
	case exp == 0x1f:
		return math.Float32frombits(sign | 0x7f800000 | frac<<13)
	default:
		return math.Float32frombits(sign | uint32(exp-15+127)<<23 | frac<<13)
	}
}

// normalize 复刻 BertNormalizer（clean_text + handle_chinese_chars +
// lowercase + strip_accents），与探针一致。
func normalizeText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == 0 || r == 0xFFFD || (unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r') {
			continue
		}
		if unicode.IsSpace(r) {
			b.WriteByte(' ')
			continue
		}
		if isCJK(r) {
			b.WriteByte(' ')
			b.WriteRune(r)
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	s = strings.ToLower(b.String())
	var out strings.Builder
	for _, r := range norm.NFD.String(s) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}

func isPunctRune(r rune) bool {
	if (r >= 33 && r <= 47) || (r >= 58 && r <= 64) || (r >= 91 && r <= 96) || (r >= 123 && r <= 126) {
		return true
	}
	return unicode.IsPunct(r)
}

// preTokenize 复刻 BertPreTokenizer：空白切分，标点逐字成词。
func preTokenize(s string) []string {
	var words []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			words = append(words, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		switch {
		case r == ' ':
			flush()
		case isPunctRune(r):
			flush()
			words = append(words, string(r))
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return words
}

// tokenize WordPiece 贪心最长匹配；整词失败或超 100 字回 [UNK]。
func (m *vecModel) tokenize(text string) []int32 {
	var ids []int32
	for _, w := range preTokenize(normalizeText(text)) {
		runes := []rune(w)
		if len(runes) > 100 {
			ids = append(ids, m.unk)
			continue
		}
		var sub []int32
		start, bad := 0, false
		for start < len(runes) {
			end := len(runes)
			var id int32
			found := false
			for end > start {
				piece := string(runes[start:end])
				if start > 0 {
					piece = "##" + piece
				}
				if v, ok := m.vocab[piece]; ok {
					id, found = v, true
					break
				}
				end--
			}
			if !found {
				bad = true
				break
			}
			sub = append(sub, id)
			start = end
		}
		if bad {
			ids = append(ids, m.unk)
		} else {
			ids = append(ids, sub...)
		}
	}
	return ids
}

// encode 查表平均 + L2 归一化，池化剔除 [UNK]。全 UNK 或空文本返回
// nil，表示无可用向量（检索时跳过，不参与融合）。
func (m *vecModel) encode(text string) []float32 {
	ids := m.tokenize(text)
	out := make([]float32, m.dim)
	n := 0
	for _, id := range ids {
		if id == m.unk {
			continue
		}
		n++
		row := m.emb[int(id)*m.dim : (int(id)+1)*m.dim]
		for i, v := range row {
			out[i] += v
		}
	}
	if n == 0 {
		return nil
	}
	inv := 1 / float32(n)
	var ss float64
	for i := range out {
		out[i] *= inv
		ss += float64(out[i]) * float64(out[i])
	}
	normLen := float32(math.Sqrt(ss))
	if normLen == 0 {
		return nil
	}
	for i := range out {
		out[i] /= normLen
	}
	return out
}

// dot 是归一化向量的点积，即余弦相似度。
func dotVec(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var s float64
	for i := range a {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}
