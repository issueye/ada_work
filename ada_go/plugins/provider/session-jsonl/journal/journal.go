// Package journal 定义 session-jsonl 的持久化抽象;单独成包以便替换 file 后端而 Provider/Session 不变。
package journal

import (
	"context"

	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// ProviderName 同时是 provider 名与插件 id。
const ProviderName = "session-jsonl"

// Journal 是单个会话日志的持久化抽象:Append 分配连续 seq 并补全 TS/SessionID/Source
// 且整批可见;ReadAll 返回已持久化事件副本;Compact 只追加摘要不重写历史。
// 同一 Journal 只由一个 actor 写,读可并发。
type Journal interface {
	ID() string
	Meta() session.Meta
	Append(events []session.Event) ([]session.Event, error)
	ReadAll() ([]session.Event, error)
	Compact(ctx context.Context, upTo uint64, summary session.Event) (session.Event, error)
	Close() error
}

// Store 是会话日志后端的工厂:Open 不存在时创建/存在时加载,Create 永远新建,
// Fork 用给定事件前缀创建子会话;ID 合法性由调用方保证。
type Store interface {
	Open(id string, meta session.Meta) (Journal, session.Meta, error)
	Create(id string, meta session.Meta) (Journal, error)
	Fork(events []session.Event, id string, meta session.Meta) (Journal, error)
}
