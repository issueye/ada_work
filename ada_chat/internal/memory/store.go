package memory

// Store 是统一记忆的存储契约。宿主只依赖它:内置实现是本地 JSON 快照,
// 以后可以换成 SQLite、向量库或远程服务,host.memory.* 与 agent 侧不用改。
//
// 约定:
//   - 所有方法都可并发调用,实现自己保证串行化;
//   - 写操作要么成功落盘,要么返回错误且不改变已存储内容;
//   - 可见性由调用方(宿主)算好 scope 传给 Search/List,Store 不再做鉴权。
type Store interface {
	// Search 在给定作用域里按相关度检索,limit<=0 用默认条数。
	Search(query string, scopes []string, limit int) ([]Record, error)
	// Write 写入一条记忆;同一作用域下正文相同返回 deduped=true(更新而不是新增)。
	// 可选 meta 是写入方附带的键值元数据，和正文/标签一样持久化；后续调用会合并
	// 提供的键（不会删除未提供的旧键）。
	Write(scope Scope, text string, tags []string, importance int, source string, meta ...map[string]string) (Record, bool, error)
	// Read 按 id 精确读取。
	Read(id string) (Record, bool, error)
	// Update 修改正文/标签/重要度;空 text 表示不改正文。
	Update(id string, text string, tags []string, importance int) (Record, error)
	// Forget 删除一条。
	Forget(id string) (bool, error)
	// List 按作用域列出(空 scope = 全部),按更新时间倒序。
	List(scope string, limit, offset int) ([]Record, int, error)
	// Stats 返回只读统计。
	Stats() (Stats, error)
}
