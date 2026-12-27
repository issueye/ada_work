// Package imghelper 是 `img-helper`:给模型读取与处理图片的一组工具。
//
// 它只消费 seam/fs:路径归一化、沙箱、工作区只读/可写、能力授权与审计都由
// fs 实现和策略负责;本插件只做参数校验、解码、像素处理与结果格式化。
// 图片读取后以 image 块回到模型(与 computer_screenshot 同一通道),不把大对象
// 塞进文字结果;输出文件经 fs 原子写落盘,单文件上限与 fs 写限制一致(4 MiB)。
package imghelper

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"math"
	pathpkg "path"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	seamfs "github.com/issueye/ada_go_v2/plugins/seam/fs"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PluginName 是插件 id 与工具来源。
const PluginName = "img-helper"

const (
	infoTool = "image_info"
	readTool = "image_read"
	editTool = "image_edit"
)

// 预算与安全上限:图片解码与像素操作都在 Go 侧完成,必须先于分配做上限判断。
const (
	// MaxSourceBytes 是单张输入图片字节上限;超出直接拒绝,避免把大文件读进内存。
	MaxSourceBytes int64 = 32 << 20
	// MaxPixels 是输入/输出单帧像素上限,防解压炸弹;约 40 MP(8000×5000)。
	MaxPixels int64 = 40_000_000
	// MaxOutputBytes 与 fs-local DefaultWriteLimit 对齐(4 MiB)。
	MaxOutputBytes = 4 << 20
	// MaxDimension 是显式 resize 的宽/高上限。
	MaxDimension = 8192
	// DefaultReadEdge 是 image_read 默认长边上限;小图不放大。
	DefaultReadEdge = 1280
	// MinEdge / MaxEdge 是 image_read.maxEdge 的允许范围。
	MinEdge = 16
	MaxEdge = 4096
	// DefaultQuality 是 JPEG 默认质量。
	DefaultQuality = 85
	// readChunk 是经 fs seam 分块读取的每块字节数(fs-local 默认单次 1 MiB)。
	readChunk = 1 << 20
)

const toolTimeout = 60 * time.Second

type helper struct {
	chain *seamfs.Chain
}

// Plugin 返回 img-helper:inject tools + fs,注册三个图片工具。
func Plugin() contract.Plugin {
	return contract.Func(PluginName, func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		reg, err := contract.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		chain, err := contract.Service[*seamfs.Chain](ctx, "fs")
		if err != nil {
			return nil, err
		}
		h := &helper{chain: chain}
		var disposers []contract.Dispose
		for _, def := range []tools.ToolDef{infoDef(h), readDef(h), editDef(h)} {
			d, rerr := reg.Register(def)
			if rerr != nil {
				for _, prior := range disposers {
					_ = prior(context.Background())
				}
				return nil, rerr
			}
			disposers = append(disposers, d)
		}
		return func(c context.Context) error {
			var first error
			for i := len(disposers) - 1; i >= 0; i-- {
				if err := disposers[i](c); err != nil && first == nil {
					first = err
				}
			}
			return first
		}, nil
	}).WithInject("tools", "fs")
}

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

// intProp 生成整数属性;lo < 0 表示不写 minimum,hi <= 0 表示不写 maximum。
func intProp(desc string, lo, hi int) map[string]any {
	p := map[string]any{"type": "integer", "description": desc}
	if lo >= 0 {
		p["minimum"] = lo
	}
	if hi > 0 {
		p["maximum"] = hi
	}
	return p
}

func enumProp(typ, desc string, vals ...any) map[string]any {
	return map[string]any{"type": typ, "enum": vals, "description": desc}
}

func objSchema(required []any, props map[string]any) *schema.Schema {
	return schema.FromMap(map[string]any{"type": "object", "required": required, "properties": props})
}

const pathDesc = "图片路径:相对 /workspace 的路径、虚拟路径，或宿主绝对路径"

func infoDef(h *helper) tools.ToolDef {
	return tools.ToolDef{
		Name: infoTool, Source: PluginName, ReadOnly: true, Timeout: toolTimeout,
		Summary: "读取图片文件的基本信息:格式、宽高、是否含透明像素、文件大小;要看图片内容用 image_read",
		Input: objSchema([]any{"path"}, map[string]any{
			"path": strProp(pathDesc),
		}),
		Handler: h.info,
	}
}

func readDef(h *helper) tools.ToolDef {
	return tools.ToolDef{
		Name: readTool, Source: PluginName, ReadOnly: true, Timeout: toolTimeout,
		Summary: "读取图片并把画面作为图片返回给模型看；可用 maxEdge 等比缩小、format 转 png/jpeg；看大图先按需限制尺寸",
		Input: objSchema([]any{"path"}, map[string]any{
			"path":    strProp(pathDesc),
			"maxEdge": intProp("返回图片长边上限（像素），默认 1280；小图不放大", MinEdge, MaxEdge),
			"format":  enumProp("string", "返回格式：png（默认，文字更清楚）或 jpeg（照片更省体积）", "png", "jpeg"),
			"quality": intProp("JPEG 质量 1-100，默认 85", 1, 100),
		}),
		Handler: h.read,
	}
}

func editDef(h *helper) tools.ToolDef {
	crop := map[string]any{
		"type": "object", "required": []any{"x", "y", "width", "height"},
		"description": "在原图像素坐标上裁剪（宽高为整数，必须落在图像范围内）",
		"properties": map[string]any{
			"x":      intProp("左上角 x（像素）", 0, 0),
			"y":      intProp("左上角 y（像素）", 0, 0),
			"width":  intProp("裁剪宽度（像素）", 1, 0),
			"height": intProp("裁剪高度（像素）", 1, 0),
		},
	}
	resize := map[string]any{
		"type":        "object",
		"description": "缩放：只给一边按比例算另一边；fit 默认 contain（完整放入框内），cover（填满后居中裁剪），stretch（拉伸到指定宽高）",
		"properties": map[string]any{
			"width":  intProp("目标宽度（像素）", 1, MaxDimension),
			"height": intProp("目标高度（像素）", 1, MaxDimension),
			"fit":    enumProp("string", "适配方式，默认 contain", "contain", "cover", "stretch"),
		},
	}
	return tools.ToolDef{
		Name: editTool, Source: PluginName, ReadOnly: false, Timeout: toolTimeout, Tags: []string{tools.TagWrite},
		Summary: "处理图片并保存为新文件:支持裁剪 crop、旋转 rotate(90/180/270)、翻转 flip、缩放 resize(contain/cover/stretch)与 png/jpeg 转换；顺序为 裁剪→旋转→翻转→缩放→编码",
		Input: objSchema([]any{"path", "out"}, map[string]any{
			"path":    strProp("输入图片路径"),
			"out":     strProp("输出图片路径（需有写权限；父目录会自动创建）"),
			"format":  enumProp("string", "输出格式；省略时按 out 扩展名推断，再退回输入格式", "png", "jpeg"),
			"quality": intProp("JPEG 质量 1-100，默认 85", 1, 100),
			"crop":    crop,
			"resize":  resize,
			"rotate":  enumProp("integer", "顺时针旋转角度；0/省略不旋转", 0, 90, 180, 270),
			"flip":    enumProp("string", "翻转方向；省略不翻转", "horizontal", "vertical", "both"),
		}),
		Handler: h.edit,
	}
}

// loaded 是一次成功解码的输入图片。
type loaded struct {
	path   seamfs.Path
	data   []byte
	img    *image.NRGBA
	format string
	width  int
	height int
}

func (h *helper) load(ctx context.Context, rawPath string) (loaded, error) {
	vp, err := toVPath(rawPath)
	if err != nil {
		return loaded{}, err
	}
	impl, err := h.chain.Get()
	if err != nil {
		return loaded{}, err
	}
	// 以 img-helper 身份访问 fs:能力授权(caps)按插件清单的 fs.read/fs.write 判定。
	fctx := contract.WithPrincipal(ctx, PluginName)
	data, err := readAll(fctx, impl, vp, MaxSourceBytes)
	if err != nil {
		return loaded{}, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return loaded{}, fmt.Errorf("无法识别图片格式（支持 png/jpeg/gif）: %v", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return loaded{}, fmt.Errorf("图片尺寸非法: %d×%d", cfg.Width, cfg.Height)
	}
	if pixels := int64(cfg.Width) * int64(cfg.Height); pixels > MaxPixels {
		return loaded{}, fmt.Errorf("图片尺寸 %d×%d（%d 像素）超过上限 %d 像素", cfg.Width, cfg.Height, pixels, MaxPixels)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return loaded{}, fmt.Errorf("解码图片失败: %v", err)
	}
	return loaded{path: vp, data: data, img: toNRGBA(img), format: format, width: cfg.Width, height: cfg.Height}, nil
}

func (h *helper) info(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	var args struct {
		Path string `json:"path"`
	}
	if err := decodeArgs(call.Args, &args); err != nil {
		return failed("参数错误: " + err.Error()), nil
	}
	item, err := h.load(ctx, args.Path)
	if err != nil {
		return failure("读取图片信息", err), nil
	}
	hasAlpha := !item.img.Opaque()
	alphaText := "不透明（无透明像素）"
	if hasAlpha {
		alphaText = "含透明像素"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "图片信息: %s\n", item.path)
	fmt.Fprintf(&b, "- 格式: %s (%s)\n", item.format, mimeOf(item.format))
	fmt.Fprintf(&b, "- 尺寸: %d×%d 像素\n", item.width, item.height)
	fmt.Fprintf(&b, "- 透明通道: %s\n", alphaText)
	fmt.Fprintf(&b, "- 文件大小: %s（%d 字节）\n", humanBytes(int64(len(item.data))), len(item.data))
	return tools.Result{
		Status:  tools.StatusOK,
		Content: textBlocks(b.String()),
		Details: details(map[string]any{
			"path": string(item.path), "format": item.format, "mimeType": mimeOf(item.format),
			"width": item.width, "height": item.height, "bytes": len(item.data), "hasAlpha": hasAlpha,
		}),
	}, nil
}

func (h *helper) read(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	var args struct {
		Path    string `json:"path"`
		MaxEdge int    `json:"maxEdge"`
		Format  string `json:"format"`
		Quality int    `json:"quality"`
	}
	if err := decodeArgs(call.Args, &args); err != nil {
		return failed("参数错误: " + err.Error()), nil
	}
	maxEdge := args.MaxEdge
	if maxEdge == 0 {
		maxEdge = DefaultReadEdge
	}
	if maxEdge < MinEdge || maxEdge > MaxEdge {
		return failed(fmt.Sprintf("maxEdge 需在 %d-%d 之间，得到 %d", MinEdge, MaxEdge, maxEdge)), nil
	}
	format, err := resolveFormat(args.Format, "png", "")
	if err != nil {
		return failed(err.Error()), nil
	}
	quality, err := resolveQuality(args.Quality)
	if err != nil {
		return failed(err.Error()), nil
	}
	item, err := h.load(ctx, args.Path)
	if err != nil {
		return failure("读取图片", err), nil
	}
	img := item.img
	outW, outH := item.width, item.height
	if maxEdge > 0 && (outW > maxEdge || outH > maxEdge) {
		scale := math.Min(float64(maxEdge)/float64(outW), float64(maxEdge)/float64(outH))
		outW = max(1, int(math.Round(float64(outW)*scale)))
		outH = max(1, int(math.Round(float64(outH)*scale)))
		img = resizeBilinear(img, outW, outH)
	}
	data, mimeType, err := encodeImage(img, format, quality)
	if err != nil {
		return failed("编码图片失败: " + err.Error()), nil
	}
	if len(data) > MaxOutputBytes {
		return failed(fmt.Sprintf("返回图片 %s 超过 %s 上限；请调小 maxEdge 或改用 format=\"jpeg\"", humanBytes(int64(len(data))), humanBytes(MaxOutputBytes))), nil
	}
	return tools.Result{
		Status: tools.StatusOK,
		Content: []llm.Block{
			{Kind: llm.BlockText, Text: fmt.Sprintf("已读取图片 %s：原图 %d×%d（%s），返回 %d×%d %s，%s。",
				item.path, item.width, item.height, item.format, outW, outH, strings.ToUpper(format), humanBytes(int64(len(data))))},
			{Kind: llm.BlockImage, MimeType: mimeType, Resource: base64.StdEncoding.EncodeToString(data)},
		},
		Details: details(map[string]any{
			"path": string(item.path), "sourceWidth": item.width, "sourceHeight": item.height, "sourceFormat": item.format,
			"image": map[string]any{"mimeType": mimeType, "width": outW, "height": outH, "bytes": len(data)},
		}),
	}, nil
}

type cropArgs struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

type resizeArgs struct {
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Fit    string `json:"fit"`
}

func (h *helper) edit(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	var args struct {
		Path    string      `json:"path"`
		Out     string      `json:"out"`
		Format  string      `json:"format"`
		Quality int         `json:"quality"`
		Crop    *cropArgs   `json:"crop"`
		Resize  *resizeArgs `json:"resize"`
		Rotate  int         `json:"rotate"`
		Flip    string      `json:"flip"`
	}
	if err := decodeArgs(call.Args, &args); err != nil {
		return failed("参数错误: " + err.Error()), nil
	}
	if strings.TrimSpace(args.Out) == "" {
		return failed("out 不能为空"), nil
	}
	quality, err := resolveQuality(args.Quality)
	if err != nil {
		return failed(err.Error()), nil
	}
	item, err := h.load(ctx, args.Path)
	if err != nil {
		return failure("读取图片", err), nil
	}
	format, err := resolveFormat(args.Format, "", args.Out)
	if err != nil {
		return failed(err.Error()), nil
	}
	if format == "" {
		if item.format == "png" || item.format == "jpeg" {
			format = item.format
		} else {
			format = "png"
		}
	}
	outPath, err := toVPath(args.Out)
	if err != nil {
		return failed("out 非法: " + err.Error()), nil
	}

	img := item.img
	var steps []string
	outW, outH := item.width, item.height
	if args.Crop != nil {
		c := args.Crop
		if c.X < 0 || c.Y < 0 || c.Width <= 0 || c.Height <= 0 || c.X+c.Width > outW || c.Y+c.Height > outH {
			return failed(fmt.Sprintf("crop 超出图片范围：图片 %d×%d，请求 x=%d y=%d %d×%d", outW, outH, c.X, c.Y, c.Width, c.Height)), nil
		}
		img = cropImage(img, c.X, c.Y, c.Width, c.Height)
		outW, outH = c.Width, c.Height
		steps = append(steps, fmt.Sprintf("裁剪(%d,%d,%d×%d)", c.X, c.Y, c.Width, c.Height))
	}
	switch args.Rotate {
	case 0:
	case 90, 180, 270:
		sw, sh := img.Bounds().Dx(), img.Bounds().Dy()
		switch args.Rotate {
		case 90:
			img = transform(img, sh, sw, func(x, y int) (int, int) { return sh - 1 - y, x })
		case 180:
			img = transform(img, sw, sh, func(x, y int) (int, int) { return sw - 1 - x, sh - 1 - y })
		default:
			img = transform(img, sh, sw, func(x, y int) (int, int) { return y, sw - 1 - x })
		}
		if args.Rotate != 180 {
			outW, outH = outH, outW
		}
		steps = append(steps, fmt.Sprintf("旋转 %d°", args.Rotate))
	default:
		return failed(fmt.Sprintf("rotate 只支持 0/90/180/270，得到 %d", args.Rotate)), nil
	}
	switch f := strings.ToLower(strings.TrimSpace(args.Flip)); f {
	case "", "none":
	case "horizontal", "vertical", "both":
		sw, sh := img.Bounds().Dx(), img.Bounds().Dy()
		img = transform(img, sw, sh, func(x, y int) (int, int) {
			if f == "horizontal" || f == "both" {
				x = sw - 1 - x
			}
			if f == "vertical" || f == "both" {
				y = sh - 1 - y
			}
			return x, y
		})
		label := map[string]string{"horizontal": "水平翻转", "vertical": "垂直翻转", "both": "水平+垂直翻转"}[f]
		steps = append(steps, label)
	default:
		return failed(fmt.Sprintf("flip 只支持 horizontal/vertical/both，得到 %q", args.Flip)), nil
	}
	if args.Resize != nil {
		resized, rw, rh, rerr := applyResize(img, *args.Resize)
		if rerr != nil {
			return failed(rerr.Error()), nil
		}
		img = resized
		outW, outH = rw, rh
		steps = append(steps, fmt.Sprintf("缩放 %d×%d", rw, rh))
	}
	if int64(outW)*int64(outH) > MaxPixels {
		return failed(fmt.Sprintf("输出尺寸 %d×%d 超过 %d 像素上限", outW, outH, MaxPixels)), nil
	}
	data, _, err := encodeImage(img, format, quality)
	if err != nil {
		return failed("编码图片失败: " + err.Error()), nil
	}
	if len(data) > MaxOutputBytes {
		return failed(fmt.Sprintf("输出图片 %s 超过 %s 上限；请缩小尺寸、降低 quality 或改用 jpeg",
			humanBytes(int64(len(data))), humanBytes(MaxOutputBytes))), nil
	}
	impl, err := h.chain.Get()
	if err != nil {
		return failure("写入图片", err), nil
	}
	fctx := contract.WithPrincipal(ctx, PluginName)
	if _, err := impl.Write(fctx, seamfs.WriteRequest{Path: outPath, Content: data, CreateDirs: true}); err != nil {
		return failure("写入图片", err), nil
	}
	stepText := "无变换"
	if len(steps) > 0 {
		stepText = strings.Join(steps, " → ")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "已保存图片: %s\n", outPath)
	fmt.Fprintf(&b, "- 输入: %s（%d×%d %s，%s）\n", item.path, item.width, item.height, item.format, humanBytes(int64(len(item.data))))
	fmt.Fprintf(&b, "- 输出: %d×%d %s，%s（%d 字节）\n", outW, outH, strings.ToUpper(format), humanBytes(int64(len(data))), len(data))
	fmt.Fprintf(&b, "- 处理: %s\n", stepText)
	return tools.Result{
		Status:  tools.StatusOK,
		Content: textBlocks(b.String()),
		Details: details(map[string]any{
			"input":  map[string]any{"path": string(item.path), "format": item.format, "width": item.width, "height": item.height, "bytes": len(item.data)},
			"output": map[string]any{"path": string(outPath), "format": format, "width": outW, "height": outH, "bytes": len(data)},
			"steps":  steps,
		}),
	}, nil
}

func decodeArgs(raw json.RawMessage, v any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("JSON 解析失败: %v", err)
	}
	return nil
}

func resolveQuality(q int) (int, error) {
	if q == 0 {
		return DefaultQuality, nil
	}
	if q < 1 || q > 100 {
		return 0, fmt.Errorf("quality 需在 1-100 之间，得到 %d", q)
	}
	return q, nil
}

// resolveFormat 归一格式:空值先看 explicitDefault,再看 out 的扩展名(推断结果)。
func resolveFormat(raw, explicitDefault, out string) (string, error) {
	f := strings.ToLower(strings.TrimSpace(raw))
	if f == "" {
		if ext := strings.ToLower(pathpkg.Ext(strings.ReplaceAll(out, `\`, "/"))); ext != "" {
			switch ext {
			case ".png":
				return "png", nil
			case ".jpg", ".jpeg":
				return "jpeg", nil
			}
		}
		return explicitDefault, nil
	}
	switch f {
	case "png":
		return "png", nil
	case "jpg", "jpeg":
		return "jpeg", nil
	default:
		return "", fmt.Errorf("不支持的输出格式 %q（只支持 png/jpeg）", raw)
	}
}

// toVPath 把模型给的路径归一成 fs seam 的虚拟路径(与 text-helper 规则一致):
// 相对路径挂到 /workspace;虚拟根原样;/host/... 保留;Windows 盘符与其它宿主绝对
// 路径编码为 /host/...;是否放行由 fs-local 的沙箱/权限判定。
func toVPath(raw string) (seamfs.Path, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("路径不能为空")
	}
	if strings.ContainsRune(s, 0) {
		return "", fmt.Errorf("路径非法: 含 NUL")
	}
	if strings.HasPrefix(s, `\\`) || strings.HasPrefix(s, "//") {
		return "", fmt.Errorf("不支持 UNC 路径: %s", s)
	}
	s = strings.ReplaceAll(s, `\`, "/")
	if len(s) >= 2 && s[1] == ':' && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) {
		if len(s) == 2 || s[2] != '/' {
			return "", fmt.Errorf("盘符路径必须是绝对路径: %s", raw)
		}
		return seamfs.Path("/host/" + s), nil
	}
	if strings.HasPrefix(s, "/") {
		for _, root := range []string{"/workspace", "/tmp", "/host", "/plugin"} {
			if s == root || strings.HasPrefix(s, root+"/") {
				return seamfs.Path(s), nil
			}
		}
		return seamfs.Path("/host" + s), nil
	}
	return seamfs.Path("/workspace/" + s), nil
}

// readAll 经 fs seam 分块读完整文件(FormatBytes 返回 base64 分块);超过 maxBytes 拒绝。
func readAll(ctx context.Context, f seamfs.FS, p seamfs.Path, maxBytes int64) ([]byte, error) {
	var out []byte
	var offset int64
	for {
		res, err := f.Read(ctx, seamfs.ReadRequest{
			Path: p, Offset: offset, Limit: readChunk, Format: seamfs.FormatBytes,
		})
		if err != nil {
			return nil, err
		}
		if offset == 0 && res.Size > maxBytes {
			return nil, fmt.Errorf("图片文件 %s 超过上限 %s", humanBytes(res.Size), humanBytes(maxBytes))
		}
		chunk, err := base64.StdEncoding.DecodeString(res.Content)
		if err != nil {
			return nil, fmt.Errorf("文件内容不是合法 base64: %v", err)
		}
		out = append(out, chunk...)
		if int64(len(out)) > maxBytes {
			return nil, fmt.Errorf("图片文件超过上限 %s", humanBytes(maxBytes))
		}
		if !res.Truncated || len(chunk) == 0 {
			return out, nil
		}
		offset += int64(len(chunk))
	}
}

func toNRGBA(src image.Image) *image.NRGBA {
	if n, ok := src.(*image.NRGBA); ok {
		return n
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func cropImage(src *image.NRGBA, x, y, w, h int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), src, image.Point{X: x, Y: y}, draw.Src)
	return dst
}

// transform 按 mapXY 把源像素搬到目标坐标;调用方按旋转/翻转后的目标尺寸新建目标图。
func transform(src *image.NRGBA, dw, dh int, mapXY func(x, y int) (int, int)) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			dx, dy := mapXY(x, y)
			copyPixel(dst, dx, dy, src, x, y)
		}
	}
	return dst
}

func copyPixel(dst *image.NRGBA, dx, dy int, src *image.NRGBA, sx, sy int) {
	do := dy*dst.Stride + dx*4
	so := sy*src.Stride + sx*4
	copy(dst.Pix[do:do+4], src.Pix[so:so+4])
}

// applyResize 按 width/height/fit 计算并执行缩放;cover 先等比放大到覆盖目标框再居中裁剪。
func applyResize(src *image.NRGBA, r resizeArgs) (*image.NRGBA, int, int, error) {
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	w, h := r.Width, r.Height
	if w < 0 || h < 0 {
		return nil, 0, 0, fmt.Errorf("resize 的 width/height 不能为负")
	}
	if w > MaxDimension || h > MaxDimension {
		return nil, 0, 0, fmt.Errorf("resize 尺寸超过单边上限 %d", MaxDimension)
	}
	fit := strings.ToLower(strings.TrimSpace(r.Fit))
	if fit == "" {
		fit = "contain"
	}
	if fit != "contain" && fit != "cover" && fit != "stretch" {
		return nil, 0, 0, fmt.Errorf("resize.fit 只支持 contain/cover/stretch，得到 %q", r.Fit)
	}
	if w == 0 && h == 0 {
		if fit != "contain" {
			return nil, 0, 0, fmt.Errorf("resize.fit=%s 需要同时给出 width 和 height", fit)
		}
		return src, sw, sh, nil
	}
	if w == 0 || h == 0 {
		if fit == "cover" || fit == "stretch" {
			return nil, 0, 0, fmt.Errorf("resize.fit=%s 需要同时给出 width 和 height", fit)
		}
	}
	switch fit {
	case "contain":
		var nw, nh int
		if w > 0 && h > 0 {
			scale := math.Min(float64(w)/float64(sw), float64(h)/float64(sh))
			nw, nh = max(1, int(math.Round(float64(sw)*scale))), max(1, int(math.Round(float64(sh)*scale)))
		} else if w > 0 {
			nw, nh = w, max(1, int(math.Round(float64(sh)*float64(w)/float64(sw))))
		} else {
			nw, nh = max(1, int(math.Round(float64(sw)*float64(h)/float64(sh)))), h
		}
		if int64(nw)*int64(nh) > MaxPixels {
			return nil, 0, 0, fmt.Errorf("输出尺寸 %d×%d 超过像素上限", nw, nh)
		}
		return resizeBilinear(src, nw, nh), nw, nh, nil
	case "stretch":
		nw, nh := w, h
		if nw == 0 {
			nw = max(1, int(math.Round(float64(sw)*float64(nh)/float64(sh))))
		}
		if nh == 0 {
			nh = max(1, int(math.Round(float64(sh)*float64(nw)/float64(sw))))
		}
		if int64(nw)*int64(nh) > MaxPixels {
			return nil, 0, 0, fmt.Errorf("输出尺寸 %d×%d 超过像素上限", nw, nh)
		}
		return resizeBilinear(src, nw, nh), nw, nh, nil
	case "cover":
		scale := math.Max(float64(w)/float64(sw), float64(h)/float64(sh))
		tw := max(w, int(math.Ceil(float64(sw)*scale)))
		th := max(h, int(math.Ceil(float64(sh)*scale)))
		if int64(tw)*int64(th) > MaxPixels {
			return nil, 0, 0, fmt.Errorf("cover 中间尺寸 %d×%d 超过像素上限", tw, th)
		}
		big := resizeBilinear(src, tw, th)
		x, y := (tw-w)/2, (th-h)/2
		return cropImage(big, x, y, w, h), w, h, nil
	default:
		return nil, 0, 0, fmt.Errorf("resize.fit 只支持 contain/cover/stretch，得到 %q", r.Fit)
	}
}

// resizeBilinear 双线性插值缩放 NRGBA;输出尺寸与输入相同时直接复制。
func resizeBilinear(src *image.NRGBA, dw, dh int) *image.NRGBA {
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	if dw == sw && dh == sh {
		dst := image.NewNRGBA(image.Rect(0, 0, sw, sh))
		copy(dst.Pix, src.Pix)
		return dst
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	xr := float64(sw) / float64(dw)
	yr := float64(sh) / float64(dh)
	for y := 0; y < dh; y++ {
		sy := (float64(y)+0.5)*yr - 0.5
		y0 := int(math.Floor(sy))
		fy := float64(sy - float64(y0))
		y1 := min(max(y0+1, 0), sh-1)
		y0 = min(max(y0, 0), sh-1)
		for x := 0; x < dw; x++ {
			sx := (float64(x)+0.5)*xr - 0.5
			x0 := int(math.Floor(sx))
			fx := float64(sx - float64(x0))
			x1 := min(max(x0+1, 0), sw-1)
			x0 = min(max(x0, 0), sw-1)
			d := dst.Pix[y*dst.Stride+x*4:]
			p00 := src.Pix[y0*src.Stride+x0*4:]
			p10 := src.Pix[y0*src.Stride+x1*4:]
			p01 := src.Pix[y1*src.Stride+x0*4:]
			p11 := src.Pix[y1*src.Stride+x1*4:]
			w00 := (1 - fx) * (1 - fy)
			w10 := fx * (1 - fy)
			w01 := (1 - fx) * fy
			w11 := fx * fy
			for c := 0; c < 4; c++ {
				v := w00*float64(p00[c]) + w10*float64(p10[c]) + w01*float64(p01[c]) + w11*float64(p11[c])
				d[c] = uint8(min(max(math.Round(v), float64(0)), float64(255)))
			}
		}
	}
	return dst
}

func encodeImage(img *image.NRGBA, format string, quality int) ([]byte, string, error) {
	var buf bytes.Buffer
	if format == "jpeg" {
		// JPEG 没有 alpha:透明像素铺到白底上,避免透明区变黑。
		flat := image.NewNRGBA(img.Bounds())
		draw.Draw(flat, flat.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
		draw.Draw(flat, flat.Bounds(), img, img.Bounds().Min, draw.Over)
		if err := jpeg.Encode(&buf, flat, &jpeg.Options{Quality: quality}); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), "image/jpeg", nil
	}
	if err := png.Encode(&buf, img); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), "image/png", nil
}

func mimeOf(format string) string {
	switch strings.ToLower(format) {
	case "jpeg", "jpg":
		return "image/jpeg"
	case "gif":
		return "image/gif"
	default:
		return "image/" + strings.ToLower(format)
	}
}

func humanBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.2f MB", float64(n)/(1024*1024))
}
func textBlocks(s string) []llm.Block {
	return []llm.Block{{Kind: llm.BlockText, Text: s}}
}
func details(v any) json.RawMessage {
	data, _ := json.Marshal(v)
	return data
}
func failed(text string) tools.Result {
	return tools.Result{Status: tools.StatusError, Content: textBlocks(text)}
}
func denied(text string) tools.Result {
	return tools.Result{Status: tools.StatusDenied, Content: textBlocks(text)}
}

// failure 把 fs seam / 解码错误翻成工具结果:拒绝与不可用是 denied,其余是 error。
func failure(action string, err error) tools.Result {
	var se *seamerr.Error
	msg := err.Error()
	if errors.As(err, &se) && se.Message != "" {
		msg = se.Message
	}
	switch {
	case seamerr.Is(err, seamerr.ErrDenied), seamerr.Is(err, seamerr.ErrUnimplemented):
		return denied(action + "被拒绝: " + msg)
	case seamerr.Is(err, seamerr.ErrCanceled), seamerr.Is(err, seamerr.ErrTimeout):
		return denied(action + "未完成: " + msg)
	default:
		return failed(action + "失败: " + msg)
	}
}
