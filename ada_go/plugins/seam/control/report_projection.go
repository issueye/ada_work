package control

// 汇报投影（批 F）：聚合网关把桌面宿主已判定好的汇报折叠行下发
// 给移动端只读渲染——定性/结论/待办/契约核对与验证折叠行/用量
// 一行，判定口径与桌面汇报卡同源（宿主拼装，移动端不重算、
// 不冒充）。它不是会话事件、不进 agent 历史：历史回放经
// LoadReply.Reports 一次带回，移动端自己发起的轮次收尾后经
// UpdateReportProjection 实时补一条；桌面发起的轮次移动端在
// turn/end 后重拉历史时随 Reports 到达。旧客户端忽略未知字段
// 与未知 update kind，行为不变。

// UpdateReportProjection 是网关下发的汇报投影更新 kind，Data 是
// ReportProjection 的 JSON。只由聚合网关发出，agent 不产生它。
const UpdateReportProjection = "report/projection"

// ReportFoldTone 是折叠行状态点色调词表：muted 无异常、amber
// 未核对/无验证、error 验证失败。移动端据此着色，不解析文案。
const (
	ReportToneMuted = "muted"
	ReportToneAmber = "amber"
	ReportToneError = "error"
)

// ReportFold 是一条可展开的折叠状态行（契约核对/验证/AGENT
// 核对）：Summary 一行状态，Lines 是点开的证据行。
type ReportFold struct {
	Title   string   `json:"title"`
	Summary string   `json:"summary"`
	Tone    string   `json:"tone,omitempty"`
	Lines   []string `json:"lines,omitempty"`
}

// ReportProjection 是一轮的汇报投影。Turn 是该轮在会话内的轮次
// 序号（0 起，只数带模式快照的轮次助手消息，收件箱合并汇报等
// 非轮次消息不计数），移动端据此把投影挂回历史里对应的助手
// 消息；序号对不上时移动端挂到最近一条无投影的助手消息，不丢。
// 机器人轮次带完整汇报（定性/结论/待办/核对/验证/用量）；
// AGENT 轮次只在轻核对异常时带一条核对折叠行，正常轮次不下发
// （静默口径与桌面一致）。
type ReportProjection struct {
	Turn       int          `json:"turn"`
	ExecMode   string       `json:"execMode"`
	Qualifier  string       `json:"qualifier,omitempty"`
	Conclusion string       `json:"conclusion,omitempty"`
	Todos      []string     `json:"todos,omitempty"`
	Folds      []ReportFold `json:"folds,omitempty"`
	Usage      string       `json:"usage,omitempty"`
	ElapsedMs  int64        `json:"elapsedMs,omitempty"`
}
