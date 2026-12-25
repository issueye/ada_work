package adaindex

// 本文件定死与宿主、工具面之间的 JSON 形状。字段名不得随意改：
// 宿主接入与 ada_go 工具面按此对接，改形状必须三方同批。

// 模型状态取值：ready 有可用向量；missing 未配置或目录/文件不存在；
// error 文件存在但损坏或形状不符。后两者都降级纯 BM25，不崩溃。
const (
	ModelReady   = "ready"
	ModelMissing = "missing"
	ModelError   = "error"
)

// 检索模式取值，缺省 hybrid。
const (
	ModeHybrid = "hybrid"
	ModeBM25   = "bm25"
	ModeVector = "vector"
)

// OpenParams 是 index.open 的参数。root 只信宿主传入（宿主已校验权限），
// 本进程只做绝对路径规范化。
type OpenParams struct {
	Root string `json:"root"`
}

// OpenResult 是 index.open 的结果。建索引是异步的：返回时 pending 可能
// 大于 0、coverage 小于 1，进度走 index.progress 事件，完成走
// index.changed。coverage 为已索引文件占已知应索引文件的比例（0..1）。
type OpenResult struct {
	Root       string  `json:"root"`
	Generation uint64  `json:"generation"`
	Files      int     `json:"files"`
	Chunks     int     `json:"chunks"`
	Coverage   float64 `json:"coverage"`
	Model      string  `json:"model"`
	Pending    int     `json:"pending"`
}

// CloseParams 是 index.close 的参数。
type CloseParams struct {
	Root string `json:"root"`
}

// CloseResult 是 index.close 的结果。closed 表示引用计数归零且工作区
// 已真正关闭；refs 是关闭后剩余引用数。未打开的 root 返回
// {closed:false, refs:0}，不报错。
type CloseResult struct {
	Closed bool `json:"closed"`
	Refs   int  `json:"refs"`
}

// SearchParams 是 index.search 的参数。limit 缺省 20、封顶 100；
// mode 缺省 hybrid。
type SearchParams struct {
	Root  string `json:"root"`
	Query string `json:"query"`
	Limit int    `json:"limit,omitempty"`
	Mode  string `json:"mode,omitempty"`
}

// Hit 是一条检索命中。path 为相对 root 的斜杠路径，line/endLine 为
// 1 起的行号区间，symbol 为所属函数/类型名（无则空串），score 的
// 语义随 mode 不同：bm25 为 BM25 原始分，vector 为余弦相似度，
// hybrid 为 RRF 融合分。
type Hit struct {
	Path    string  `json:"path"`
	Line    int     `json:"line"`
	EndLine int     `json:"endLine"`
	Symbol  string  `json:"symbol"`
	Snippet string  `json:"snippet"`
	Score   float64 `json:"score"`
}

// SearchResult 是 index.search 的结果。generation/coverage/pending/
// model 明示本次结果所基于的快照状态，调用方据此判断是否完整。
type SearchResult struct {
	Hits       []Hit   `json:"hits"`
	Generation uint64  `json:"generation"`
	Coverage   float64 `json:"coverage"`
	Pending    int     `json:"pending"`
	Model      string  `json:"model"`
}

// TouchParams 是 index.touch 的参数。paths 为绝对路径（相对路径按
// root 解析），宿主写文件后调用以同步更新，返回后立即可搜。
type TouchParams struct {
	Root  string   `json:"root"`
	Paths []string `json:"paths"`
}

// TouchResult 是 index.touch 的结果。updated 为内容真正变化（含删除、
// 变为排除）的文件数；hash 未变的只更新 stat、不计数、不升 generation。
type TouchResult struct {
	Updated    int    `json:"updated"`
	Generation uint64 `json:"generation"`
}

// StatusParams 是 index.status 的参数，root 可空（空则列全部已打开工作区）。
type StatusParams struct {
	Root string `json:"root,omitempty"`
}

// RebuildParams 是 index.rebuild 的参数。root 必须是已打开的工作区
// （含 search/touch 自动打开、refs 为 0 者）；未打开或正在构建时
// 返回错误明示，不自动打开、不排队。
type RebuildParams struct {
	Root string `json:"root"`
}

// RootStatus 是单个工作区的状态，也是 index.rebuild 的结果形状。
// refs 为引用计数（契约外附加字段）。cacheBytes 为该 root 缓存目录
// 内文件总字节数，cacheDir 为其绝对路径。updatedAt 为最近一次索引
// 内容变更（或重建）时刻的 Unix 毫秒，0 表示从未变更；现有 JSON
// 无时间字段且以数值为主，选毫秒数值免宿主做时区/格式解析，温启动
// 时以缓存文件 mtime 近似。building 表示初始构建或重建进行中；
// buildDone/buildTotal 与 index.progress 事件同口径：已索引文件数 /
// 已索引+待处理+读失败文件数，空闲且无失败时两者相等。
type RootStatus struct {
	Root       string  `json:"root"`
	Generation uint64  `json:"generation"`
	Files      int     `json:"files"`
	Chunks     int     `json:"chunks"`
	Coverage   float64 `json:"coverage"`
	Pending    int     `json:"pending"`
	Model      string  `json:"model"`
	Refs       int     `json:"refs"`
	CacheBytes int64   `json:"cacheBytes"`
	CacheDir   string  `json:"cacheDir"`
	UpdatedAt  int64   `json:"updatedAt"`
	Building   bool    `json:"building"`
	BuildDone  int     `json:"buildDone"`
	BuildTotal int     `json:"buildTotal"`
}

// StatusResult 是 index.status 的结果。dataDir/modelDir/modelError 为
// 契约外附加字段：dataDir 未配置时是临时目录，必须在此明示。
type StatusResult struct {
	Roots      []RootStatus `json:"roots"`
	Model      string       `json:"model"`
	DataDir    string       `json:"dataDir"`
	ModelDir   string       `json:"modelDir,omitempty"`
	ModelError string       `json:"modelError,omitempty"`
}

// ProgressEvent 是 index.progress 事件帧的载荷：done/total 为本轮
// 已索引/已知应索引文件数。
type ProgressEvent struct {
	Root  string `json:"root"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
}

// ChangedEvent 是 index.changed 事件帧的载荷：索引内容已变更，
// generation 为变更后的代际，pending 为尚待处理文件数。
type ChangedEvent struct {
	Root       string `json:"root"`
	Generation uint64 `json:"generation"`
	Pending    int    `json:"pending"`
}

// ---- 内部数据模型（同时是 gob 持久化形状，字段须导出） ----

// fileState 记录一个已索引文件的身份：内容 hash 与 stat 快照。
// stat 先行比对、hash 确认，避免每次轮询都读文件。
type fileState struct {
	Hash    string
	Size    int64
	ModTime int64 // UnixNano
}

// chunk 是一个索引块。身份为 路径+符号名+内容 hash（ID 字段）。
// TF 为 BM25 词频（含符号/路径加权），Vec 为 L2 归一化静态向量
// （模型缺失或全 UNK 时为 nil）。chunk 一经创建不再修改，快照间共享。
type chunk struct {
	ID      string
	Path    string // 相对 root 的斜杠路径
	Line    int
	EndLine int
	Symbol  string
	Text    string
	Hash    string // 内容 sha256 前 16 位十六进制
	TF      map[string]int
	DocLen  int
	Vec     []float32
}

// deltaEntry 是 delta 层对单个路径的覆盖：Deleted 为墓碑，
// 否则 State/Chunks 整体替换基线中该路径的内容。
type deltaEntry struct {
	Path    string
	Deleted bool
	State   fileState
	Chunks  []*chunk
}

// layer 是不可变基线层：文件状态与按路径分组的块。
type layer struct {
	Files  map[string]fileState
	Chunks map[string][]*chunk
}

func newLayer() *layer {
	return &layer{Files: map[string]fileState{}, Chunks: map[string][]*chunk{}}
}
