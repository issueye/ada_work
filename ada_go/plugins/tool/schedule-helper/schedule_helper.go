// Package toolschedule 是 `schedule-helper`:把定时任务(创建/查看/删除/启停)暴露成模型工具。
//
// 边界:
//   - 它只管理任务清单,不负责到点执行:清单存在工作区的 `.ada/schedules.json`,
//     桌面宿主(ada_chat)的调度循环到点后把 prompt 发回这个工作区的会话来跑一轮;
//     没有桌面宿主在跑时任务不会触发,工具结果里如实说明;
//   - 清单是**跨宿主共享的文件**:agent 用 fs seam 读写,桌面宿主直接用本地文件读写;
//     两边都以整文件原子写落盘,同时修改时以后写者为准;
//   - cron 是 5 段表达式,语义与 platform/sched 一致(分 时 日 月 周)。
package toolschedule

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	"github.com/issueye/ada_go_v2/platform/sched"
	seamfs "github.com/issueye/ada_go_v2/plugins/seam/fs"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PluginName 是插件 id 与工具来源。
const PluginName = "schedule-helper"

// 工具名。
const (
	createTool = "schedule_create"
	listTool   = "schedule_list"
	deleteTool = "schedule_delete"
	toggleTool = "schedule_toggle"
)

// 共享清单的位置与上限。路径必须与 ada_chat 的 app.SchedulePath 保持一致。
const (
	storePath       = "/workspace/.ada/schedules.json"
	storeVersion    = 1
	storeReadLimit  = 1 << 20
	maxTasks        = 200
	maxTitleRunes   = 120
	maxPromptRunes  = 4000
	defaultListSize = 50
	defaultTimeout  = 30 * time.Second
)

// task 是清单里的一条定时任务;字段名与 ada_chat 的 app.ScheduleTask 完全一致。
//
// botId/sessionId/last* 是桌面宿主写的运行时字段:agent 只读它们用于展示,
// 自己创建任务时留空。
type task struct {
	ID         string `json:"id"`
	Title      string `json:"title,omitempty"`
	Cron       string `json:"cron"`
	Prompt     string `json:"prompt"`
	Enabled    bool   `json:"enabled"`
	BotID      int    `json:"botId,omitempty"`
	SessionID  int    `json:"sessionId,omitempty"`
	CreatedAt  string `json:"createdAt,omitempty"`
	LastRunAt  string `json:"lastRunAt,omitempty"`
	LastStatus string `json:"lastStatus,omitempty"`
	LastError  string `json:"lastError,omitempty"`
}

// store 是清单文件的根;version 预留升级位。
type store struct {
	Version int     `json:"version"`
	Tasks   []*task `json:"tasks"`
}

// helper 是插件实例;它只持有 fs 链,读写都按调用 ctx 解析工作区。
type helper struct {
	fs *seamfs.Chain
}

// Plugin 返回 schedule-helper:inject tools 与 fs,注册四个定时任务工具。
func Plugin() kernel.Plugin {
	return kernel.Func(PluginName, func(ctx *kernel.Context, cfg kernel.Config) (kernel.Dispose, error) {
		registry, err := kernel.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		chain, err := kernel.Service[*seamfs.Chain](ctx, "fs")
		if err != nil {
			return nil, err
		}
		h := &helper{fs: chain}
		disposers := make([]kernel.Dispose, 0, 4)
		for _, def := range []tools.ToolDef{h.createDef(), h.listDef(), h.deleteDef(), h.toggleDef()} {
			dispose, err := registry.Register(def)
			if err != nil {
				for _, d := range disposers {
					_ = d(context.Background())
				}
				return nil, err
			}
			disposers = append(disposers, dispose)
		}
		return func(context.Context) error {
			for _, d := range disposers {
				_ = d(context.Background())
			}
			return nil
		}, nil
	}).WithInject("tools", "fs")
}

func (h *helper) createDef() tools.ToolDef {
	return tools.ToolDef{
		Name:    createTool,
		Summary: "创建定时任务(5 段 cron);到点由桌面宿主在「定时·标题」会话里跑一轮",
		Timeout: defaultTimeout,
		Source:  PluginName,
		Input: schema.FromMap(map[string]any{
			"type":     "object",
			"required": []any{"cron", "prompt"},
			"properties": map[string]any{
				"cron": map[string]any{
					"type":        "string",
					"minLength":   1,
					"description": "5 段 cron:分 时 日 月 周。例:0 9 * * * 每天 9:00;*/30 * * * * 每 30 分钟",
				},
				"prompt": map[string]any{
					"type":        "string",
					"minLength":   1,
					"maxLength":   maxPromptRunes,
					"description": "到点要执行的指令(原样作为用户消息发给 agent)",
				},
				"title": map[string]any{
					"type":        "string",
					"maxLength":   maxTitleRunes,
					"description": "任务名;留空时从 prompt 截取",
				},
				"enabled": map[string]any{
					"type":        "boolean",
					"description": "是否立即启用,缺省 true",
				},
			},
		}),
		Handler: h.create,
	}
}

func (h *helper) listDef() tools.ToolDef {
	return tools.ToolDef{
		Name:     listTool,
		Summary:  "查看当前的定时任务:cron、启用状态、下次触发与上次运行",
		ReadOnly: true,
		Timeout:  defaultTimeout,
		Source:   PluginName,
		Input: schema.FromMap(map[string]any{
			"type": "object",
			"properties": map[string]any{
				"limit": map[string]any{
					"type": "integer", "minimum": 1, "maximum": maxTasks,
					"description": "返回条数上限,缺省 50",
				},
			},
		}),
		Handler: h.list,
	}
}

func (h *helper) deleteDef() tools.ToolDef {
	return tools.ToolDef{
		Name:    deleteTool,
		Summary: "删除一条定时任务",
		Timeout: defaultTimeout,
		Source:  PluginName,
		Input: schema.FromMap(map[string]any{
			"type":     "object",
			"required": []any{"id"},
			"properties": map[string]any{
				"id": map[string]any{
					"type":        "string",
					"minLength":   1,
					"description": "任务 id,先用 schedule_list 查",
				},
			},
		}),
		Handler: h.remove,
	}
}

func (h *helper) toggleDef() tools.ToolDef {
	return tools.ToolDef{
		Name:    toggleTool,
		Summary: "启用/停用一条定时任务;enabled 省略时切换当前状态",
		Timeout: defaultTimeout,
		Source:  PluginName,
		Input: schema.FromMap(map[string]any{
			"type":     "object",
			"required": []any{"id"},
			"properties": map[string]any{
				"id": map[string]any{
					"type":        "string",
					"minLength":   1,
					"description": "任务 id",
				},
				"enabled": map[string]any{
					"type":        "boolean",
					"description": "目标状态;省略时取反",
				},
			},
		}),
		Handler: h.toggle,
	}
}

// create 校验 cron 与字段后追加一条;ID 用随机十六进制,工作区文件由 fs 原子写。
func (h *helper) create(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	var args struct {
		Cron    string `json:"cron"`
		Prompt  string `json:"prompt"`
		Title   string `json:"title"`
		Enabled *bool  `json:"enabled"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return toolErr("schedule_create 参数解析失败: " + err.Error()), nil
	}
	cron := strings.TrimSpace(args.Cron)
	if _, err := sched.ParseCron(cron); err != nil {
		return toolErr("cron 非法: " + err.Error()), nil
	}
	prompt := strings.TrimSpace(args.Prompt)
	if prompt == "" {
		return toolErr("prompt 不能为空"), nil
	}
	if len([]rune(prompt)) > maxPromptRunes {
		return toolErr(fmt.Sprintf("prompt 太长(上限 %d 字符)", maxPromptRunes)), nil
	}
	title := clipRunes(strings.TrimSpace(args.Title), maxTitleRunes)
	if title == "" {
		title = clipRunes(prompt, 40)
	}
	enabled := true
	if args.Enabled != nil {
		enabled = *args.Enabled
	}

	f, err := h.resource(ctx)
	if err != nil {
		return toolErr(err.Error()), nil
	}
	st, err := f.load(ctx)
	if err != nil {
		return toolErr(err.Error()), nil
	}
	if len(st.Tasks) >= maxTasks {
		return toolErr(fmt.Sprintf("任务数已达上限 %d,先删掉不用的", maxTasks)), nil
	}
	id, err := newID(st)
	if err != nil {
		return toolErr("生成任务 id 失败: " + err.Error()), nil
	}
	now := time.Now()
	st.Tasks = append(st.Tasks, &task{
		ID: id, Title: title, Cron: cron, Prompt: prompt, Enabled: enabled,
		CreatedAt: now.Format(time.RFC3339),
	})
	if err := f.save(ctx, st); err != nil {
		return toolErr("保存定时任务失败: " + err.Error()), nil
	}
	out := map[string]any{
		"id": id, "title": title, "cron": cron, "enabled": enabled,
		"next": nextText(cron, now), "count": len(st.Tasks),
		"rev": "到点由桌面宿主发回会话;没有宿主进程时任务不会触发",
	}
	return jsonResult(out), nil
}

// list 返回任务清单与计算出的下次触发时间。
func (h *helper) list(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if len(call.Args) > 0 {
		if err := json.Unmarshal(call.Args, &args); err != nil {
			return toolErr("schedule_list 参数解析失败: " + err.Error()), nil
		}
	}
	if args.Limit <= 0 {
		args.Limit = defaultListSize
	}
	if args.Limit > maxTasks {
		args.Limit = maxTasks
	}
	f, err := h.resource(ctx)
	if err != nil {
		return toolErr(err.Error()), nil
	}
	st, err := f.load(ctx)
	if err != nil {
		return toolErr(err.Error()), nil
	}
	now := time.Now()
	type row struct {
		ID         string `json:"id"`
		Title      string `json:"title"`
		Cron       string `json:"cron"`
		Prompt     string `json:"prompt,omitempty"`
		Enabled    bool   `json:"enabled"`
		Next       string `json:"next,omitempty"`
		LastRunAt  string `json:"lastRunAt,omitempty"`
		LastStatus string `json:"lastStatus,omitempty"`
		LastError  string `json:"lastError,omitempty"`
	}
	rows := make([]row, 0, len(st.Tasks))
	for _, t := range st.Tasks {
		if t == nil {
			continue
		}
		if len(rows) >= args.Limit {
			break
		}
		r := row{
			ID: t.ID, Title: t.Title, Cron: t.Cron, Prompt: clipRunes(t.Prompt, 200),
			Enabled: t.Enabled, LastRunAt: t.LastRunAt, LastStatus: t.LastStatus, LastError: t.LastError,
		}
		if t.Enabled {
			r.Next = nextText(t.Cron, now)
		}
		rows = append(rows, r)
	}
	out := map[string]any{"count": len(st.Tasks), "tasks": rows}
	return jsonResult(out), nil
}

// remove 按 id 删掉一条;不存在时返回错误而不是静默成功。
func (h *helper) remove(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	var args struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return toolErr("schedule_delete 参数解析失败: " + err.Error()), nil
	}
	id := strings.TrimSpace(args.ID)
	if id == "" {
		return toolErr("id 不能为空"), nil
	}
	f, err := h.resource(ctx)
	if err != nil {
		return toolErr(err.Error()), nil
	}
	st, err := f.load(ctx)
	if err != nil {
		return toolErr(err.Error()), nil
	}
	kept := st.Tasks[:0]
	deleted := false
	for _, t := range st.Tasks {
		if t != nil && t.ID == id {
			deleted = true
			continue
		}
		kept = append(kept, t)
	}
	if !deleted {
		return toolErr("没有这条任务: " + id), nil
	}
	st.Tasks = kept
	if err := f.save(ctx, st); err != nil {
		return toolErr("保存定时任务失败: " + err.Error()), nil
	}
	return jsonResult(map[string]any{"deleted": id, "count": len(st.Tasks)}), nil
}

// toggle 改启用状态;enabled 省略时取反。
func (h *helper) toggle(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	var args struct {
		ID      string `json:"id"`
		Enabled *bool  `json:"enabled"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return toolErr("schedule_toggle 参数解析失败: " + err.Error()), nil
	}
	id := strings.TrimSpace(args.ID)
	if id == "" {
		return toolErr("id 不能为空"), nil
	}
	f, err := h.resource(ctx)
	if err != nil {
		return toolErr(err.Error()), nil
	}
	st, err := f.load(ctx)
	if err != nil {
		return toolErr(err.Error()), nil
	}
	var found *task
	for _, t := range st.Tasks {
		if t != nil && t.ID == id {
			found = t
			break
		}
	}
	if found == nil {
		return toolErr("没有这条任务: " + id), nil
	}
	found.Enabled = !found.Enabled
	if args.Enabled != nil {
		found.Enabled = *args.Enabled
	}
	if err := f.save(ctx, st); err != nil {
		return toolErr("保存定时任务失败: " + err.Error()), nil
	}
	out := map[string]any{"id": found.ID, "enabled": found.Enabled}
	if found.Enabled {
		out["next"] = nextText(found.Cron, time.Now())
	}
	return jsonResult(out), nil
}

// resource 取当前 ctx 的 fs 实现;工作区绑定由调用方 ctx 决定。
func (h *helper) resource(ctx context.Context) (*storeFile, error) {
	fsys, err := h.fs.Get()
	if err != nil {
		return nil, fmt.Errorf("定时任务需要 fs 服务: %w", err)
	}
	return &storeFile{fs: fsys}, nil
}

// storeFile 是一次调用里的清单读写句柄。
type storeFile struct {
	fs seamfs.FS
}

// load 读清单;文件不存在时返回空清单(不是错误)。
func (f *storeFile) load(ctx context.Context) (*store, error) {
	res, err := f.fs.Read(ctx, seamfs.ReadRequest{Path: storePath, Limit: storeReadLimit})
	if err != nil {
		if seamerr.Is(err, seamfs.CodeNotFound) {
			return &store{Version: storeVersion}, nil
		}
		return nil, fmt.Errorf("读取 %s 失败: %w", storePath, err)
	}
	var st store
	if strings.TrimSpace(res.Content) == "" {
		return &store{Version: storeVersion}, nil
	}
	if err := json.Unmarshal([]byte(res.Content), &st); err != nil {
		return nil, fmt.Errorf("%s 不是合法 JSON: %w", storePath, err)
	}
	if st.Version == 0 {
		st.Version = storeVersion
	}
	if st.Version != storeVersion {
		return nil, fmt.Errorf("%s 版本 %d 不认识(当前 %d)", storePath, st.Version, storeVersion)
	}
	return &st, nil
}

// save 整文件原子写(fs provider 负责原子替换);CreateDirs 会补 .ada 目录。
func (f *storeFile) save(ctx context.Context, st *store) error {
	st.Version = storeVersion
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化定时任务失败: %w", err)
	}
	if _, err := f.fs.Write(ctx, seamfs.WriteRequest{
		Path: storePath, Content: append(data, '\n'), CreateDirs: true,
	}); err != nil {
		return fmt.Errorf("写入 %s 失败: %w", storePath, err)
	}
	return nil
}

// newID 生成不重复的 task id;随机后缀避免多实例同时创建时撞车。
func newID(st *store) (string, error) {
	for i := 0; i < 8; i++ {
		b := make([]byte, 4)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		id := "sch-" + hex.EncodeToString(b)
		ours := true
		for _, t := range st.Tasks {
			if t != nil && t.ID == id {
				ours = false
				break
			}
		}
		if ours {
			return id, nil
		}
	}
	return "", fmt.Errorf("连续生成 8 个 id 都重复")
}

// nextText 计算下一次触发并格式化成短文本;cron 非法或 5 年无解时返回空串。
func nextText(cron string, after time.Time) string {
	parsed, err := sched.ParseCron(cron)
	if err != nil {
		return ""
	}
	next, ok := parsed.Next(after)
	if !ok {
		return ""
	}
	return next.Format("2006-01-02 15:04")
}

// clipRunes 按字符数截断,避免把长 prompt 原样塞回给模型。
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func jsonResult(v any) tools.Result {
	b, err := json.Marshal(v)
	if err != nil {
		return toolErr("结果序列化失败: " + err.Error())
	}
	return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: string(b)}}}
}

func toolErr(msg string) tools.Result {
	return tools.Result{Status: tools.StatusError, Content: []llm.Block{{Kind: llm.BlockText, Text: msg}}}
}
