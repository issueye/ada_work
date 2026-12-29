package app

// 机器人主轮三插件装载核对与降级明示(批2)。
//
// 背景:快速派发纪律/转后台软闸(policy/robot-dispatch)、主轮工具面
// 收窄与 declare_short_task(policy/robot-tool-face)、回合完成核对
// 小结(policy/completion-audit)已从宿主/agent-loop 下沉为 agent 层
// 插件,由 preset 组合决定是否装载。旧 preset(enable 白名单没有
// 三者)、旧 presets/plugins 配新二进制(清单缺失)、或用户只停用
// 其一时,对应能力静默消失:宿主 preamble 与角色纪律若仍无条件
// 宣称收窄面与 declare_short_task,模型会被告知假事实,用户在插件
// 列表里连行都看不到、无从发现。
//
// 本文件是宿主侧单一核对点:按实际装载(Caps 报告)> preset 与
// 停用意图预测的顺序折算降级登记表状态,供 preamble 投影、插件
// 列表补行与 footer/列表降级明示共用同一口径。核对只明示,不
// 自动改 preset、不替用户启用插件、不拒绝发送(不硬闸)。
//
// 登记表数据驱动(下沉批0):插件在清单 degradation 段自声明
// group/name/loss/order,宿主从 preset 插件目录清单与 Caps
// PluginDetails 两处收集声明合并成登记表——新 policy 插件只需
// 在清单登记并进 preset 分档,宿主不再写死 id。下方三件种子
// 只作旧 preset/旧 plugins/旧 agent(清单与 Caps 都没有声明)
// 的兜底:没有它们,旧组合升级后三件缺失会重新静默,与批2
// 之前的行为不等价;声明在场时以声明为准覆盖种子同 id 条目。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// 机器人主轮三插件 id:与 ada_go/plugins/policy/* 的插件 id 同名,
// 宿主只认线形状字符串,不 import agent 实现。
const (
	RobotDispatchPluginID   = "robot-dispatch"
	RobotToolFacePluginID   = "robot-tool-face"
	CompletionAuditPluginID = "completion-audit"
	ToolDisciplinePluginID  = "tool-discipline"
	TurnBudgetPluginID      = "turn-budget"
	// PlanPluginID 是 core/plan(下沉批C 尾注入迁入后登记):
	// 缺失时不只没 plan 工具,当前计划也不再注入请求。
	PlanPluginID = "plan"
	// ValidationGuidePluginID 是 policy/validation-guide
	// (下沉批C 验证发现+说明迁入):缺失时机器人主轮没有
	// 【验证闭环】注入,判定仍在宿主不降级。
	ValidationGuidePluginID = "validation-guide"
	// ToolExposurePluginID 是 policy/tool-exposure(下沉批D
	// 暴露裁剪迁入):缺失时全部工具 schema 直接暴露(全暴露
	// 降级),工具索引随之无隐藏集可注入。
	ToolExposurePluginID = "tool-exposure"
)

// RobotModeDegradationGroup 是机器人模式降级组名:清单
// degradation.group 与它相等才进本登记表,其它组由各自宿主
// 面消费,不混进机器人模式明示。
const RobotModeDegradationGroup = "robot-mode"

// RobotPolicyPlugin 是一条降级登记:展示名与缺失时失去什么。
type RobotPolicyPlugin struct {
	ID    string
	Group string
	Name  string
	// Loss 是缺失/停用时机器人模式失去的能力(一句话,界面与
	// preamble 明示共用)。
	Loss  string
	Order int
}

// RobotPolicyPlugins 是旧组合兜底种子(见文件头):顺序即明示
// 顺序。真实登记表由 RobotPolicyStatusFor 合并声明现算,
// 本表只保证旧 preset/旧 plugins/旧 agent 下三件缺失仍明示。
var RobotPolicyPlugins = []RobotPolicyPlugin{
	{ID: RobotDispatchPluginID, Group: RobotModeDegradationGroup, Name: "机器人派发", Loss: "快速派发纪律注入、转后台软提醒、轮内软注入与模型分工提示", Order: 10},
	{ID: RobotToolFacePluginID, Group: RobotModeDegradationGroup, Name: "机器人工具面", Loss: "主轮工具面收窄与 declare_short_task 展开", Order: 20},
	{ID: CompletionAuditPluginID, Group: RobotModeDegradationGroup, Name: "回合核对", Loss: "回合完成核对小结【完成核对】、同类失败换策略提示与续跑快照", Order: 30},
	{ID: ToolDisciplinePluginID, Group: RobotModeDegradationGroup, Name: "工具纪律", Loss: "工具纪律注入(机器人/AGENT 主轮与子代理按模式分流)", Order: 40},
	{ID: TurnBudgetPluginID, Group: RobotModeDegradationGroup, Name: "单轮预算", Loss: "单轮预算分档软反馈与预算口径注入(80%/100%/200%)", Order: 50},
	{ID: PlanPluginID, Group: RobotModeDegradationGroup, Name: "会话计划", Loss: "plan_set/plan_update/plan_show/brief_amend 工具与当前计划尾注入", Order: 60},
	{ID: ValidationGuidePluginID, Group: RobotModeDegradationGroup, Name: "验证闭环", Loss: "验证命令发现与【验证闭环】说明注入", Order: 70},
	{ID: ToolExposurePluginID, Group: RobotModeDegradationGroup, Name: "工具暴露", Loss: "工具暴露裁剪(常用工具直暴露、其余走工具索引),缺失时全部工具 schema 直接暴露", Order: 80},
}

// IsRobotPolicySeed 报告 id 是否旧组合种子件之一(展示分类
// 等只需认已知件的宿主面用;登记表全集看 Status.Entries)。
func IsRobotPolicySeed(id string) bool {
	for _, p := range RobotPolicyPlugins {
		if p.ID == id {
			return true
		}
	}
	return false
}

// RobotPolicyState 是单个插件的装载判定。
type RobotPolicyState int

const (
	// RobotPolicyUnknown 无法核对(进程未报告且 preset 不可读):
	// 不宣称在场、也不断言缺失,投影走条件式表述。
	RobotPolicyUnknown RobotPolicyState = iota
	// RobotPolicyPresent 已装载(实际报告,或按 preset/停用意图
	// 预计下次启动装载)。
	RobotPolicyPresent
	// RobotPolicyMissing 未装载/已停用:对应能力确实不在。
	RobotPolicyMissing
)

// RobotPolicyEntry 是登记表一条与其装载判定。
type RobotPolicyEntry struct {
	Plugin RobotPolicyPlugin
	State  RobotPolicyState
}

// RobotPolicyStatus 是降级登记表装载状态快照。Source 标判定
// 来源:"caps"=运行中进程实际报告;"preset"=进程未报告,按
// preset 文件与停用意图预测;"unknown"=无从核对。Entries 是
// 数据驱动登记表全集(明示顺序);Dispatch/ToolFace/
// CompletionAudit/ToolDiscipline/TurnBudget/Plan/ValidationGuide 是种子件的投影——它们各有专属 preamble
// 文案,单独留字段,值恒与 Entries 同步(手工构造的旧测试
// 只填三字段时 Entries 为空,各方法回退种子表折算)。
type RobotPolicyStatus struct {
	Dispatch        RobotPolicyState
	ToolFace        RobotPolicyState
	CompletionAudit RobotPolicyState
	ToolDiscipline  RobotPolicyState
	TurnBudget      RobotPolicyState
	Plan            RobotPolicyState
	ValidationGuide RobotPolicyState
	ToolExposure    RobotPolicyState
	Entries         []RobotPolicyEntry
	Source          string
}

// entries 返回生效登记表:现算 Entries 优先,手工构造回退种子。
func (s RobotPolicyStatus) entries() []RobotPolicyEntry {
	if len(s.Entries) > 0 {
		return s.Entries
	}
	out := make([]RobotPolicyEntry, 0, len(RobotPolicyPlugins))
	for _, p := range RobotPolicyPlugins {
		out = append(out, RobotPolicyEntry{Plugin: p, State: s.legacyStateOf(p.ID)})
	}
	return out
}

func (s RobotPolicyStatus) legacyStateOf(id string) RobotPolicyState {
	switch id {
	case RobotDispatchPluginID:
		return s.Dispatch
	case RobotToolFacePluginID:
		return s.ToolFace
	case CompletionAuditPluginID:
		return s.CompletionAudit
	case ToolDisciplinePluginID:
		return s.ToolDiscipline
	case TurnBudgetPluginID:
		return s.TurnBudget
	case PlanPluginID:
		return s.Plan
	case ValidationGuidePluginID:
		return s.ValidationGuide
	case ToolExposurePluginID:
		return s.ToolExposure
	}
	return RobotPolicyUnknown
}

// StateOf 按插件 id 取状态;不在登记表返回 Unknown。
func (s RobotPolicyStatus) StateOf(id string) RobotPolicyState {
	for _, e := range s.entries() {
		if e.Plugin.ID == id {
			return e.State
		}
	}
	return RobotPolicyUnknown
}

// Missing 返回缺失/停用的插件登记(明示顺序);全在场或仅未知
// 时为空——未知不断言降级,只走条件式投影。
func (s RobotPolicyStatus) Missing() []RobotPolicyPlugin {
	var out []RobotPolicyPlugin
	for _, e := range s.entries() {
		if e.State == RobotPolicyMissing {
			out = append(out, e.Plugin)
		}
	}
	return out
}

// GenericMissing 返回种子件之外缺失的登记:它们没有专属
// preamble 文案,靠通用句明示失去什么。
func (s RobotPolicyStatus) GenericMissing() []RobotPolicyPlugin {
	var out []RobotPolicyPlugin
	for _, p := range s.Missing() {
		if !IsRobotPolicySeed(p.ID) {
			out = append(out, p)
		}
	}
	return out
}

// Degraded 报告机器人模式是否已确认降级(至少一插件缺失/停用)。
func (s RobotPolicyStatus) Degraded() bool { return len(s.Missing()) > 0 }

// NoticeText 是降级明示全文(插件列表横幅/版本弹窗共用):
// 逐项点名缺哪个、失去什么,并给恢复路径;未降级返回空串。
func (s RobotPolicyStatus) NoticeText() string {
	missing := s.Missing()
	if len(missing) == 0 {
		return ""
	}
	var parts []string
	for _, p := range missing {
		parts = append(parts, p.ID+"（"+p.Name+"）未装载/已停用，失去"+p.Loss)
	}
	head := "机器人模式降级："
	if s.Source == "preset" {
		head = "机器人模式预计降级（进程未启动，按当前 preset 与停用设置核对）："
	}
	return head + strings.Join(parts, "；") +
		"。请把 presets/plugins 与 ada 运行时换新到同批，或在插件列表启用后重启机器人进程；" +
		"降级期间主轮按未收窄工具面运行、汇报自行逐项核对，界面与模型提示均已按实际装载投影。"
}

// degradationRegistry 合并登记表:种子兜底 < preset 清单声明
// < Caps 声明(运行中进程报告的声明最新)。只收 robot-mode
// 组;声明缺 loss/group 不合形状的忽略(清单校验在 agent 侧
// 已拦,宿主扫描只读不报错,不能让坏清单拖垮明示)。同 id
// 声明覆盖种子:name 缺省回退种子名/清单名/id。
func degradationRegistry(preset presetPlugins, bot *Bot) []RobotPolicyPlugin {
	byID := map[string]RobotPolicyPlugin{}
	var order []string
	put := func(pl RobotPolicyPlugin) {
		if pl.ID == "" || pl.Group != RobotModeDegradationGroup || strings.TrimSpace(pl.Loss) == "" {
			return
		}
		if _, ok := byID[pl.ID]; !ok {
			order = append(order, pl.ID)
		}
		if pl.Name == "" {
			if old, ok := byID[pl.ID]; ok {
				pl.Name = old.Name
			}
		}
		if pl.Name == "" {
			pl.Name = pl.ID
		}
		byID[pl.ID] = pl
	}
	for _, seed := range RobotPolicyPlugins {
		put(seed)
	}
	for id, mf := range preset.manifests {
		if mf.degradation != nil {
			put(RobotPolicyPlugin{ID: id, Group: mf.degradation.Group,
				Name: mf.degradation.Name, Loss: mf.degradation.Loss, Order: mf.degradation.Order})
		}
	}
	if bot != nil && bot.Caps != nil {
		for _, d := range bot.Caps.PluginDetails {
			if d.Degradation != nil {
				put(RobotPolicyPlugin{ID: strings.TrimSpace(d.ID), Group: d.Degradation.Group,
					Name: d.Degradation.Name, Loss: d.Degradation.Loss, Order: d.Degradation.Order})
			}
		}
	}
	out := make([]RobotPolicyPlugin, 0, len(order))
	for _, id := range order {
		out = append(out, byID[id])
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// RobotPolicyStatusFor 核对某机器人的降级登记表装载状态。
//
// 判定顺序:
//  1. bot.Caps 非空(运行中进程 initialize 报告):以实际装配清单
//     为准。用户刚改停用意图但进程未重启时,实际装载仍是旧装配,
//     按它投影才与模型本轮看到的一致;重启后 Caps 刷新自会改判。
//     登记表仍合并 preset 声明:缺失件不在 Caps 里,它的声明
//     只能从 preset 清单读;旧 plugins 无声明时种子兜底。
//  2. Caps 为空:按 preset 文件(enable 白名单/disable/插件目录
//     清单)与该机器人有效停用意图预测下次启动的装载。停用意图
//     单独成立时即使 preset 不可读也判缺失(重启后必然不装)。
//  3. preset 不可读且无停用意图:Unknown,不猜。
func (a *App) RobotPolicyStatusFor(bot *Bot) RobotPolicyStatus {
	preset := a.cachedPresetPlugins()
	registry := degradationRegistry(preset, bot)
	st := RobotPolicyStatus{Source: "unknown"}
	if bot != nil && bot.Caps != nil {
		loaded := map[string]bool{}
		for _, id := range bot.Caps.Plugins {
			loaded[strings.TrimSpace(id)] = true
		}
		for _, d := range bot.Caps.PluginDetails {
			loaded[strings.TrimSpace(d.ID)] = true
		}
		st.Source = "caps"
		for _, pl := range registry {
			st.Entries = append(st.Entries, RobotPolicyEntry{
				Plugin: pl, State: presentOrMissing(loaded[pl.ID]),
			})
		}
		st.syncSeedFields()
		return st
	}
	if preset.readable {
		st.Source = "preset"
	}
	for _, pl := range registry {
		state := RobotPolicyUnknown
		switch {
		case a != nil && !a.EffectivePluginEnabled(bot, pl.ID):
			// 全局停用或该机器人显式关:下次启动注入停用集,
			// 必然不装载,与 preset 内容无关。
			state = RobotPolicyMissing
			if st.Source == "unknown" {
				st.Source = "preset"
			}
		case preset.readable:
			state = presentOrMissing(preset.includes(pl.ID))
		}
		st.Entries = append(st.Entries, RobotPolicyEntry{Plugin: pl, State: state})
	}
	st.syncSeedFields()
	return st
}

// syncSeedFields 把 Entries 里种子件状态投影到专属字段。
func (s *RobotPolicyStatus) syncSeedFields() {
	for _, e := range s.Entries {
		switch e.Plugin.ID {
		case RobotDispatchPluginID:
			s.Dispatch = e.State
		case RobotToolFacePluginID:
			s.ToolFace = e.State
		case CompletionAuditPluginID:
			s.CompletionAudit = e.State
		case ToolDisciplinePluginID:
			s.ToolDiscipline = e.State
		case TurnBudgetPluginID:
			s.TurnBudget = e.State
		case PlanPluginID:
			s.Plan = e.State
		case ValidationGuidePluginID:
			s.ValidationGuide = e.State
		case ToolExposurePluginID:
			s.ToolExposure = e.State
		}
	}
}

func presentOrMissing(ok bool) RobotPolicyState {
	if ok {
		return RobotPolicyPresent
	}
	return RobotPolicyMissing
}

// presetPlugins 是 preset 文件里与三插件判定相关的部分:
// enable 白名单(非空时不在名单即不装配)、disable 名单、以及
// plugins 目录里实际扫到的插件清单 id 集(旧 plugins 配新
// 二进制时清单缺失,preset 再怎么写也装不上)。
type presetPlugins struct {
	readable bool
	enable   map[string]bool // nil 表示无白名单
	disable  map[string]bool
	// manifests 是 plugins 目录扫到的清单 id -> 摘要(kind 与
	// degradation 自声明);scanned 为 false 表示目录不可扫
	// (路径不存在等),此时不凭清单判缺失。
	manifests map[string]presetManifest
	scanned   bool
}

// presetManifest 是扫描清单时保留的摘要:kind 定来源/等级,
// degradation 进降级登记表。只读这两段,其余字段不关心。
type presetManifest struct {
	kind        string
	degradation *CapPluginDegradation
}

func (p presetPlugins) includes(id string) bool {
	if p.disable[id] {
		return false
	}
	if p.enable != nil && !p.enable[id] {
		return false
	}
	if p.scanned {
		if _, ok := p.manifests[id]; !ok {
			return false
		}
	}
	return true
}

// preset 缓存:footer/插件列表每帧都可能核对,只按
// path+mtime+size 失效重读,不每帧读文件扫目录。
var presetPluginsCache struct {
	sync.Mutex
	path    string
	modTime time.Time
	size    int64
	at      time.Time
	value   presetPlugins
}

func (a *App) cachedPresetPlugins() presetPlugins {
	path := ""
	if a != nil {
		path = strings.TrimSpace(a.Prefs.AgentPreset)
	}
	if path == "" {
		return presetPlugins{}
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return presetPlugins{}
	}
	presetPluginsCache.Lock()
	defer presetPluginsCache.Unlock()
	// 5 秒 TTL:只换 plugins 目录不换 preset 时预测也能自愈,
	// 又不至于每帧扫目录;进程起来后一律以 Caps 实际报告为准。
	if presetPluginsCache.path == path &&
		presetPluginsCache.modTime.Equal(info.ModTime()) &&
		presetPluginsCache.size == info.Size() &&
		time.Since(presetPluginsCache.at) < 5*time.Second {
		return presetPluginsCache.value
	}
	value := readPresetPlugins(path)
	presetPluginsCache.path = path
	presetPluginsCache.modTime = info.ModTime()
	presetPluginsCache.size = info.Size()
	presetPluginsCache.at = time.Now()
	presetPluginsCache.value = value
	return value
}

// readPresetPlugins 读 preset 的 enable/disable/plugins 三字段
// (其余字段不关心,未知字段不报错——宿主核对不是 preset 校验,
// 校验归 agent 装配期)。读/解析失败返回 readable=false。
func readPresetPlugins(path string) presetPlugins {
	data, err := os.ReadFile(path)
	if err != nil {
		return presetPlugins{}
	}
	var raw struct {
		Plugins []string `json:"plugins"`
		Enable  []string `json:"enable"`
		Disable []string `json:"disable"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return presetPlugins{}
	}
	out := presetPlugins{readable: true, disable: map[string]bool{}}
	if len(raw.Enable) > 0 {
		out.enable = map[string]bool{}
		for _, id := range raw.Enable {
			out.enable[strings.TrimSpace(id)] = true
		}
	}
	for _, id := range raw.Disable {
		out.disable[strings.TrimSpace(id)] = true
	}
	// 扫 plugins 目录的清单 id:发布包平铺一层、源码仓
	// plugins/policy/<id> 两层,限深 3 层足够;任一目录可读
	// 即算扫过,全不可读则不凭清单判缺失(scanned=false)。
	out.manifests = map[string]presetManifest{}
	base := filepath.Dir(path)
	for _, dir := range raw.Plugins {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(base, dir)
		}
		if scanPluginManifestIDs(dir, 0, out.manifests) {
			out.scanned = true
		}
	}
	return out
}

// PresetPluginKind 返回 preset plugins 目录清单里某插件的 kind
// 与是否扫到:插件列表给停用未装载行定来源/等级用(停用后重启
// 不在 caps 里,不能把机器人插件误标桌面)。preset 不可读或
// 目录不可扫时 ok=false,不猜。
func (a *App) PresetPluginKind(id string) (string, bool) {
	preset := a.cachedPresetPlugins()
	if !preset.scanned {
		return "", false
	}
	mf, ok := preset.manifests[strings.TrimSpace(id)]
	return mf.kind, ok
}

// scanPluginManifestIDs 把 dir 下含 plugin.json 的目录名与清单
// kind 收进 into(插件 id 即目录名,与 loader 口径一致);返回
// dir 是否可读。限深与限量防病态目录拖慢核对。
func scanPluginManifestIDs(dir string, depth int, into map[string]presetManifest) bool {
	if depth > 3 || len(into) > 4096 {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		sub := filepath.Join(dir, e.Name())
		if data, err := os.ReadFile(filepath.Join(sub, "plugin.json")); err == nil {
			var mf struct {
				Kind        string                `json:"kind"`
				Degradation *CapPluginDegradation `json:"degradation"`
			}
			_ = json.Unmarshal(data, &mf)
			into[e.Name()] = presetManifest{kind: strings.TrimSpace(mf.Kind), degradation: mf.Degradation}
			continue
		}
		scanPluginManifestIDs(sub, depth+1, into)
	}
	return true
}
