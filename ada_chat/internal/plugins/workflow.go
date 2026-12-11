package plugins

// 流程编排面板的宿主服务:把「这个机器人工作区里有哪些流程、各自最近跑成什么样」
// 读成一份只读快照给 UI 插件。
//
// 边界:
//   - 只读。流程定义与运行记录都归 agent 的 workflow-helper 写,宿主不定义格式,
//     也不在这里跑流程——面板只回答「有什么、跑到哪了」。
//   - 数据源是「当前会话所属机器人」的工作区:定义在 `workflows/*.json`,
//     运行记录在 `.ada/workflow/runs/*.json`(与 workflow-helper 的默认目录一致)。
//   - 读不到就是空列表 + 一句人话,不让面板画一个空白页还以为是没建过流程。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// 与 workflow-helper 的默认目录保持一致;插件配置改过目录时面板会显示实际路径。
const (
	workflowPluginID = "workflow-helper"
	workflowDefDir   = "workflows"
	workflowRunDir   = ".ada/workflow/runs"
	workflowStepMax  = 200
)

// workflowNameRe 与 agent 侧 workflow_run 的名字校验同一套:文件名即流程名。
var workflowNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

// WorkflowInfo 是一次面板快照。
type WorkflowInfo struct {
	HasBot    bool              `json:"hasBot"`
	Workspace string            `json:"workspace"`
	Dir       string            `json:"dir"`
	RunDir    string            `json:"runDir"`
	Error     string            `json:"error,omitempty"`
	Workflows []WorkflowDefInfo `json:"workflows"`
}

// WorkflowDefInfo 是一条流程定义的展示数据。
type WorkflowDefInfo struct {
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Path        string             `json:"path"`
	Steps       []WorkflowStepInfo `json:"steps"`
	Error       string             `json:"error,omitempty"`
	Run         *WorkflowRunInfo   `json:"run,omitempty"`
}

// WorkflowStepInfo 是一步:只有 id 与动作类型,正文在定义文件里。
type WorkflowStepInfo struct {
	ID   string          `json:"id"`
	Kind string          `json:"kind"`
	Raw  json.RawMessage `json:"raw,omitempty"`
}

// WorkflowRunInfo 是某条流程最近一次运行的摘要。
type WorkflowRunInfo struct {
	RunID     string `json:"runId"`
	Workflow  string `json:"workflow"`
	Completed int    `json:"completed"`
	Skipped   int    `json:"skipped"`
	Failed    string `json:"failed,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
	// CompletedIDs / SkippedIDs 给画布按步骤上色;计数另给一份,面板不用重算。
	CompletedIDs []string `json:"completedIds,omitempty"`
	SkippedIDs   []string `json:"skippedIds,omitempty"`
}

// workflowInfo 读当前机器人的工作区;没有会话或没有工作区时给出可读原因。
func (h *Host) workflowInfo() WorkflowInfo {
	b := h.currentBot()
	if b == nil {
		return WorkflowInfo{Error: "先选择一个会话:流程定义与运行记录都挂在机器人的工作区里"}
	}
	// 进程实际拿到的 cwd 才算数:项目目录留空时 ada 会按机器人家目录解析,
	// workflows/ 与 .ada/workflow/runs/ 都长在那个目录下。
	ws := strings.TrimSpace(b.Resolved)
	if ws == "" {
		ws = strings.TrimSpace(b.Workspace)
	}
	if ws == "" {
		return WorkflowInfo{Error: "这个机器人还没有工作区,先给它指定一个目录"}
	}
	info := WorkflowInfo{
		HasBot:    true,
		Workspace: ws,
		Dir:       filepath.Join(ws, workflowDefDir),
		RunDir:    filepath.Join(ws, workflowRunDir),
		Workflows: []WorkflowDefInfo{},
	}
	runs := workflowRuns(info.RunDir)
	info.Workflows = workflowDefs(info.Dir, runs)
	if len(info.Workflows) == 0 {
		info.Error = "工作区里还没有流程定义(workflows/*.json)" + runHint(runs)
	}
	return info
}

// runHint 在有运行记录却没有定义时说明一句:通常是流程文件被删/改名了。
func runHint(runs map[string]WorkflowRunInfo) string {
	if len(runs) == 0 {
		return ""
	}
	return ";运行记录还有 " + strconv.Itoa(len(runs)) + " 份,可能是定义文件被移走了"
}

// workflowDefs 列定义并解析;单条定义写坏了只影响它自己那行,不影响整块面板。
func workflowDefs(dir string, runs map[string]WorkflowRunInfo) []WorkflowDefInfo {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []WorkflowDefInfo{}
	}
	out := make([]WorkflowDefInfo, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		name := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		def, rawName, derr := parseWorkflowDef(path)
		def.Name = name
		// 定义里的 workflow 字段优先:它与 workflow_run 用的名字是同一个。
		if rawName != "" {
			def.Name = rawName
		}
		def.Path = path
		if derr != nil {
			def.Error = derr.Error()
		}
		if run, ok := runs[def.Name]; ok {
			r := run
			def.Run = &r
		}
		out = append(out, def)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// workflowDefFile 是定义文件的只读投影:只取面板要显示的那几个字段。
type workflowDefFile struct {
	Workflow    string            `json:"workflow"`
	Description string            `json:"description"`
	Steps       []json.RawMessage `json:"steps"`
}

func parseWorkflowDef(path string) (WorkflowDefInfo, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return WorkflowDefInfo{}, "", err
	}
	var f workflowDefFile
	if err := json.Unmarshal(data, &f); err != nil {
		return WorkflowDefInfo{}, "", &workflowParseError{msg: "不是合法 JSON: " + err.Error()}
	}
	steps := make([]WorkflowStepInfo, 0, len(f.Steps))
	for _, raw := range f.Steps {
		if len(steps) >= workflowStepMax {
			break
		}
		var probe map[string]json.RawMessage
		if err := json.Unmarshal(raw, &probe); err != nil {
			steps = append(steps, WorkflowStepInfo{ID: "?", Kind: "坏步骤"})
			continue
		}
		id := rawString(probe["id"])
		kind := "缺少动作"
		switch {
		case probe["tool"] != nil:
			kind = "tool:" + rawString(probe["tool"])
		case probe["agent"] != nil:
			kind = "agent"
		case probe["llm"] != nil:
			kind = "llm"
		}
		steps = append(steps, WorkflowStepInfo{ID: id, Kind: kind, Raw: raw})
	}
	return WorkflowDefInfo{Description: strings.TrimSpace(f.Description), Steps: steps}, strings.TrimSpace(f.Workflow), nil
}

// workflowParseError 让「定义写坏了」这类消息只出现在那一行,不复用错误码词汇。
type workflowParseError struct{ msg string }

func (e *workflowParseError) Error() string { return e.msg }

// workflowRuns 读运行记录:每个 runId 一个文件,取 workflow 名 -> 最近一次。
// 只看摘要字段,不解析 values(那里面是整份步骤结果,面板用不上)。
func workflowRuns(dir string) map[string]WorkflowRunInfo {
	out := map[string]WorkflowRunInfo{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			continue
		}
		var f struct {
			RunID     string   `json:"runId"`
			Workflow  string   `json:"workflow"`
			Failed    string   `json:"failed"`
			UpdatedAt string   `json:"updatedAt"`
			Completed []string `json:"completed"`
			Skipped   []string `json:"skipped"`
		}
		if err := json.Unmarshal(data, &f); err != nil || f.Workflow == "" {
			continue
		}
		run := WorkflowRunInfo{
			RunID: f.RunID, Workflow: f.Workflow, Completed: len(f.Completed),
			Skipped: len(f.Skipped), Failed: f.Failed, UpdatedAt: f.UpdatedAt,
			CompletedIDs: append([]string(nil), f.Completed...),
			SkippedIDs:   append([]string(nil), f.Skipped...),
		}
		if prev, ok := out[f.Workflow]; ok && prev.UpdatedAt >= run.UpdatedAt {
			continue
		}
		out[f.Workflow] = run
	}
	return out
}

func rawString(raw json.RawMessage) string {
	var s string
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &s)
	}
	return strings.TrimSpace(s)
}

// —— 写入(新建/改流程)。面板是编辑器,不是执行器:这里只落盘定义文件。 ——

// WorkflowSaveInput 是面板保存一条流程的参数。
type WorkflowSaveInput struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Steps       []json.RawMessage `json:"steps"`
}

// workflowSave 校验后原子写回 <工作区>/workflows/<name>.json。
//
// 写入与 agent 侧的 workflow-helper 共用同一份文件:两边都只写这一个文件,
// 不做锁——定义是数据,手改与模型写的冲突只影响下一次运行,不会损坏别的东西。
func (h *Host) workflowSave(in WorkflowSaveInput) (WorkflowInfo, error) {
	b := h.currentBot()
	ws := ""
	if b != nil {
		ws = strings.TrimSpace(b.Resolved)
		if ws == "" {
			ws = strings.TrimSpace(b.Workspace)
		}
	}
	if ws == "" {
		return WorkflowInfo{}, &workflowParseError{msg: "先选择一个会话:流程定义挂在机器人的工作区里"}
	}
	name := strings.TrimSpace(in.Name)
	if !workflowNameRe.MatchString(name) {
		return WorkflowInfo{}, &workflowParseError{msg: "流程名只能包含字母、数字、点、下划线与短横线(1-64 字)"}
	}
	if len(in.Steps) == 0 {
		return WorkflowInfo{}, &workflowParseError{msg: "至少要有一步"}
	}
	if len(in.Steps) > workflowStepMax {
		return WorkflowInfo{}, &workflowParseError{msg: "步骤过多(上限 50)"}
	}
	steps, err := normalizeWorkflowSteps(in.Steps)
	if err != nil {
		return WorkflowInfo{}, err
	}
	doc := map[string]any{
		"workflow":    name,
		"description": strings.TrimSpace(in.Description),
		"steps":       steps,
	}
	body, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return WorkflowInfo{}, err
	}
	dir := filepath.Join(ws, workflowDefDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return WorkflowInfo{}, err
	}
	path := filepath.Join(dir, name+".json")
	// 原子写:先写同目录临时文件再改名,避免写一半留下坏定义。
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return WorkflowInfo{}, err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return WorkflowInfo{}, err
	}
	info := h.workflowInfo()
	info.Error = ""
	return info, nil
}

// normalizeWorkflowSteps 守住三条最低契约:id 唯一、tool/agent/llm 三选一、步骤是对象。
// 更细的字段(参数、when、retry)交给 agent 侧的 workflow-helper 在运行前校验,
// 宿主不复制它的规则,免得两套校验漂移。
func normalizeWorkflowSteps(raw []json.RawMessage) ([]map[string]json.RawMessage, error) {
	out := make([]map[string]json.RawMessage, 0, len(raw))
	ids := map[string]bool{}
	for i, item := range raw {
		var step map[string]json.RawMessage
		if err := json.Unmarshal(item, &step); err != nil {
			return nil, &workflowParseError{msg: "第 " + strconv.Itoa(i+1) + " 步不是对象"}
		}
		id := rawString(step["id"])
		if id == "" {
			return nil, &workflowParseError{msg: "第 " + strconv.Itoa(i+1) + " 步缺少 id"}
		}
		if ids[id] {
			return nil, &workflowParseError{msg: "步骤 id 重复: " + id}
		}
		ids[id] = true
		kinds := 0
		for _, key := range []string{"tool", "agent", "llm"} {
			if step[key] != nil {
				kinds++
			}
		}
		if kinds != 1 {
			return nil, &workflowParseError{msg: "步骤 " + id + " 必须在 tool / agent / llm 里选且只选一个"}
		}
		out = append(out, step)
	}
	return out, nil
}

// workflowDelete 删掉一条定义(运行记录保留,面板会提示「定义文件被移走了」)。
func (h *Host) workflowDelete(name string) (WorkflowInfo, error) {
	b := h.currentBot()
	if b == nil {
		return WorkflowInfo{}, &workflowParseError{msg: "先选择一个会话"}
	}
	ws := strings.TrimSpace(b.Resolved)
	if ws == "" {
		ws = strings.TrimSpace(b.Workspace)
	}
	if ws == "" {
		return WorkflowInfo{}, &workflowParseError{msg: "这个机器人还没有工作区"}
	}
	if !workflowNameRe.MatchString(name) {
		return WorkflowInfo{}, &workflowParseError{msg: "流程名非法: " + name}
	}
	path := filepath.Join(ws, workflowDefDir, name+".json")
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return WorkflowInfo{}, err
	}
	info := h.workflowInfo()
	info.Error = ""
	return info, nil
}

// exposeWorkflow 注册 host.workflow.*;读取只读,写入只落定义文件。
func (h *Host) exposeWorkflow() {
	_ = h.adat.ExposeHost("host", "workflow.get", func() WorkflowInfo { return h.workflowInfo() })
	_ = h.adat.ExposeHost("host", "workflow.save", func(in WorkflowSaveInput) (WorkflowInfo, error) {
		return h.workflowSave(in)
	})
	_ = h.adat.ExposeHost("host", "workflow.delete", func(name string) (WorkflowInfo, error) {
		return h.workflowDelete(name)
	})
}
