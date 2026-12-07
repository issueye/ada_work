// Package computerhelper 是 `computer-helper`:让模型看到 agent 所在机器的屏幕。
//
// 它只消费 seam/computer:选屏、抓屏、编码在 provider(computer-win32),要不要先问
// 用户在 policy(computer-guard)。图片以 image 块回到模型,字节全程留在 Go 侧,
// 不过插件的 JSON 边界(AGENTS §5.6)。没有 computer 服务或平台不支持时直接
// 拒绝并说明原因,不假装成功。
package computerhelper

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	seamcomputer "github.com/issueye/ada_go_v2/plugins/seam/computer"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PluginName 是插件 id 与工具来源。
const PluginName = "computer-helper"

const (
	displaysTool   = "computer_displays"
	screenshotTool = "computer_screenshot"
)

// screenshotTimeout 给审批留时间:computer-guard 默认等用户最多 120 秒。
const screenshotTimeout = 3 * time.Minute

// monitor 参数的两个特殊值。
const (
	monitorActive  = "active"
	monitorPrimary = "primary"
)

type helper struct {
	kctx *kernel.Context
}

// Plugin 返回 computer-helper:inject tools,按需读取 computer,注册两个只读工具。
//
// computer 是可选依赖: seam 没挂上时工具照样注册,调用时如实返回 denied,
// 而不是让整个插件停在 pending。
func Plugin() kernel.Plugin {
	return kernel.Func(PluginName, func(ctx *kernel.Context, _ kernel.Config) (kernel.Dispose, error) {
		tl, err := kernel.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		h := &helper{kctx: ctx}
		var disposers []kernel.Dispose
		for _, def := range []tools.ToolDef{displaysDef(h), screenshotDef(h)} {
			d, rerr := tl.Register(def)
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
	}).WithInject("tools").WithOptional("computer")
}

// screen 取当前链上的 Screen。每次调用都重新取:装饰器与 provider 可能晚于本插件挂上。
func (h *helper) screen() (seamcomputer.Screen, error) {
	v, ok := h.kctx.TryService("computer")
	if !ok {
		return nil, seamerr.Unimplemented("computer", "没有 computer 服务:请启用 seam-computer 与 computer-win32")
	}
	chain, ok := v.(*seamcomputer.Chain)
	if !ok {
		return nil, seamerr.Unimplemented("computer", "computer 服务类型不对")
	}
	return chain.Get()
}

func displaysDef(h *helper) tools.ToolDef {
	return tools.ToolDef{
		Name: displaysTool, Summary: "列出这台机器的显示器:索引、是否主屏、分辨率与缩放;截屏前用它选显示器",
		ReadOnly: true, Source: PluginName,
		Input: schema.FromMap(map[string]any{
			"type": "object", "properties": map[string]any{},
		}),
		Handler: h.displays,
	}
}

func screenshotDef(h *helper) tools.ToolDef {
	return tools.ToolDef{
		Name: screenshotTool, Summary: "截取屏幕并把画面作为图片返回给你看;首次使用需要用户授权",
		ReadOnly: true, Timeout: screenshotTimeout, Source: PluginName,
		Input: schema.FromMap(map[string]any{
			"type": "object",
			"properties": map[string]any{
				"monitor": map[string]any{
					"oneOf": []any{
						map[string]any{"type": "string"},
						map[string]any{"type": "integer", "minimum": 0},
					},
					"description": "截哪块显示器:\"" + monitorActive + "\"(默认,鼠标所在)、\"" + monitorPrimary +
						"\"(主屏),或 computer_displays 返回的索引(如 \"1\" 或 1)",
				},
				"region": map[string]any{
					"type": "object", "required": []any{"x", "y", "width", "height"},
					"properties":  regionProperties(),
					"description": "只截显示器里的一块矩形,物理像素,原点是所选显示器的左上角;省略则截整块屏幕",
				},
				"maxEdge": map[string]any{
					"type": "integer", "minimum": seamcomputer.MinMaxEdge, "maximum": seamcomputer.MaxMaxEdge,
					"description": "返回图片长边的上限,原图更长时等比缩小;默认 " +
						strconv.Itoa(seamcomputer.DefaultMaxEdge) + "。调大更清楚,但更占上下文",
				},
				"format": map[string]any{
					"type": "string", "enum": []any{seamcomputer.FormatPNG, seamcomputer.FormatJPEG},
					"description": "默认 png(文字边缘更锐利);照片、视频画面用 jpeg 更省体积",
				},
			},
		}),
		Handler: h.screenshot,
	}
}

func regionProperties() map[string]any {
	prop := func(name, desc string) map[string]any {
		return map[string]any{"type": "integer", "description": desc}
	}
	return map[string]any{
		"x":      prop("x", "区域左上角在显示器内的横坐标,物理像素"),
		"y":      prop("y", "区域左上角在显示器内的纵坐标,物理像素"),
		"width":  map[string]any{"type": "integer", "minimum": 1, "description": "区域宽度,物理像素"},
		"height": map[string]any{"type": "integer", "minimum": 1, "description": "区域高度,物理像素"},
	}
}

func (h *helper) displays(ctx context.Context, _ tools.CallInfo) (tools.Result, error) {
	screen, err := h.screen()
	if err != nil {
		return screenFailure(err), nil
	}
	mons, err := screen.Monitors(ctx)
	if err != nil {
		return screenFailure(err), nil
	}
	if len(mons) == 0 {
		return failed("没有检测到显示器"), nil
	}
	return tools.Result{
		Status:  tools.StatusOK,
		Content: textBlocks(displaysText(mons) + "computer_screenshot 的 region 用物理像素,原点是所选显示器的左上角。"),
		Details: details(map[string]any{"displays": displayInfos(mons)}),
	}, nil
}

type screenshotArgs struct {
	Monitor json.RawMessage      `json:"monitor"`
	Region  *seamcomputer.Region `json:"region"`
	MaxEdge int                  `json:"maxEdge"`
	Format  string               `json:"format"`
}

func (h *helper) screenshot(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	screen, err := h.screen()
	if err != nil {
		return screenFailure(err), nil
	}
	var args screenshotArgs
	if len(call.Args) > 0 {
		if err := json.Unmarshal(call.Args, &args); err != nil {
			return failed("参数不是合法 JSON: " + err.Error()), nil
		}
	}
	req := seamcomputer.Request{Monitor: seamcomputer.MonitorActive, Region: args.Region, MaxEdge: args.MaxEdge, Format: args.Format}
	which, err := parseMonitor(args.Monitor)
	if err != nil {
		return failed(err.Error()), nil
	}
	switch which {
	case monitorPrimary:
		mons, err := screen.Monitors(ctx)
		if err != nil {
			return screenFailure(err), nil
		}
		idx := -1
		for _, m := range mons {
			if m.Primary {
				idx = m.Index
				break
			}
		}
		if idx < 0 {
			return failed("没有标记为主屏的显示器;用 computer_displays 查看,再按索引截取"), nil
		}
		req.Monitor = idx
	case monitorActive:
	default:
		idx, err := strconv.Atoi(which)
		if err != nil {
			return failed("monitor 只能是 \"active\"、\"primary\" 或 computer_displays 里的显示器索引,得到 " + strconv.Quote(which)), nil
		}
		req.Monitor = idx
	}

	// 把工具调用身份带给策略层:审批卡才能挂到这次调用上。
	ctx = seamcomputer.WithCall(ctx, call.ID, screenshotTool)
	cap, err := screen.Capture(ctx, req)
	if err != nil {
		return screenFailure(err), nil
	}

	// 截屏之后再列一次显示器:模型下一步要截局部时,需要坐标与缩放。
	mons, _ := screen.Monitors(ctx)
	return tools.Result{
		Status: tools.StatusOK,
		Content: []llm.Block{
			{Kind: llm.BlockText, Text: screenshotText(cap, req, mons)},
			{Kind: llm.BlockImage, MimeType: cap.Image.MimeType, Resource: base64.StdEncoding.EncodeToString(cap.Image.Data)},
		},
		Details: details(map[string]any{
			"display":      displayInfo(cap.Monitor),
			"sourceWidth":  cap.SourceWidth,
			"sourceHeight": cap.SourceHeight,
			"scale":        cap.Scale,
			"image":        map[string]any{"mimeType": cap.Image.MimeType, "width": cap.Image.Width, "height": cap.Image.Height, "bytes": len(cap.Image.Data)},
		}),
	}, nil
}

// parseMonitor 解析 monitor 参数:active(含省略)/ primary / 索引。
// 索引写成字符串或数字都接受——schema 两种都放行,模型不必猜。
func parseMonitor(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return monitorActive, nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" {
			return monitorActive, nil
		}
		return s, nil
	}
	var n int
	if json.Unmarshal(raw, &n) == nil && n >= 0 {
		return strconv.Itoa(n), nil
	}
	return "", fmt.Errorf("monitor 只能是 %q、%q 或 computer_displays 里的显示器索引", monitorActive, monitorPrimary)
}

// screenFailure 把 seam 错误翻成工具结果:能力缺失、被拒绝、被取消是 denied
// (换了做法也不会成功,别重试);其余是 error。
func screenFailure(err error) tools.Result {
	var se *seamerr.Error
	msg := err.Error()
	if errors.As(err, &se) {
		msg = se.Message
	}
	switch {
	case seamerr.Is(err, seamerr.ErrUnimplemented):
		return denied("当前环境不能截屏: " + msg)
	case seamerr.Is(err, seamerr.ErrDenied):
		return denied("没有截屏,未获授权: " + msg)
	case seamerr.Is(err, seamerr.ErrCanceled), seamerr.Is(err, seamerr.ErrTimeout), seamerr.Is(err, seamerr.ErrContext):
		return denied("截屏没有完成: " + msg)
	default:
		return failed("截屏失败: " + msg)
	}
}

func displaysText(mons []seamcomputer.Monitor) string {
	var b strings.Builder
	fmt.Fprintf(&b, "共 %d 块显示器(物理像素;坐标是它在虚拟桌面上的位置,主屏左上角是原点):\n", len(mons))
	for _, m := range mons {
		fmt.Fprintf(&b, "- 显示器 %d:%s,位于 (%d,%d),缩放 %s\n", m.Index, displayDesc(m), m.Bounds.Min.X, m.Bounds.Min.Y, scaleText(m.Scale))
	}
	return b.String()
}

// screenshotText 说明截到了什么、图片与原图的关系,并在缩过小时提示改截局部。
func screenshotText(cap seamcomputer.Capture, req seamcomputer.Request, mons []seamcomputer.Monitor) string {
	var b strings.Builder
	what := "整屏"
	if req.Region != nil {
		what = fmt.Sprintf("区域 (%d,%d) %d×%d", req.Region.X, req.Region.Y, req.Region.Width, req.Region.Height)
	}
	fmt.Fprintf(&b, "已截取显示器 %d(%s)的%s:原图 %d×%d,图片 %d×%d",
		cap.Monitor.Index, displayDesc(cap.Monitor), what, cap.SourceWidth, cap.SourceHeight, cap.Image.Width, cap.Image.Height)
	if cap.Scale < 1 {
		fmt.Fprintf(&b, "(等比缩小到 %s)", scaleText(cap.Scale))
	} else {
		b.WriteString("(未缩放)")
	}
	fmt.Fprintf(&b, ",%s,%d KB。\n", formatName(cap.Image.MimeType), (len(cap.Image.Data)+1023)/1024)
	if cap.Scale < 1 {
		b.WriteString("图片被缩小过,小字可能看不清;用 region 只截关心的那块区域,局部不会被缩小。\n")
	}
	if len(mons) > 0 {
		b.WriteString("显示器:")
		for i, m := range mons {
			if i > 0 {
				b.WriteString(";")
			}
			fmt.Fprintf(&b, "%d=%s %d×%d @(%d,%d) 缩放 %s", m.Index, displayDesc(m), m.Width(), m.Height(), m.Bounds.Min.X, m.Bounds.Min.Y, scaleText(m.Scale))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// displayDesc 是「主屏」或「副屏」。
func displayDesc(m seamcomputer.Monitor) string {
	if m.Primary {
		return "主屏"
	}
	return "副屏"
}

func scaleText(scale float64) string {
	if scale <= 0 {
		return "未知"
	}
	// 保留一位小数:同时消掉 0.6125×100 这类运算的浮点尾数。
	percent := math.Round(scale*1000) / 10
	if percent == math.Trunc(percent) {
		return strconv.Itoa(int(percent)) + "%"
	}
	return strconv.FormatFloat(percent, 'f', 1, 64) + "%"
}

func formatName(mimeType string) string {
	if mimeType == "image/jpeg" {
		return seamcomputer.FormatJPEG
	}
	return seamcomputer.FormatPNG
}

func displayInfos(mons []seamcomputer.Monitor) []map[string]any {
	out := make([]map[string]any, 0, len(mons))
	for _, m := range mons {
		out = append(out, displayInfo(m))
	}
	return out
}

func displayInfo(m seamcomputer.Monitor) map[string]any {
	return map[string]any{
		"index": m.Index, "primary": m.Primary, "width": m.Width(), "height": m.Height(),
		"x": m.Bounds.Min.X, "y": m.Bounds.Min.Y, "scale": m.Scale,
	}
}

func textBlocks(s string) []llm.Block {
	return []llm.Block{{Kind: llm.BlockText, Text: s}}
}

func denied(text string) tools.Result {
	return tools.Result{Status: tools.StatusDenied, Content: textBlocks(text)}
}

func failed(text string) tools.Result {
	return tools.Result{Status: tools.StatusError, Content: textBlocks(text)}
}

func details(v any) json.RawMessage {
	data, _ := json.Marshal(v)
	return data
}
