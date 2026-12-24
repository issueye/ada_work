package session

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"sync"

	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// ProjectionTurnStats 是默认轮次统计投影的稳定名字。
const ProjectionTurnStats = "turn-stats"

// Projection 是会话派生状态的纯函数。
//
// 约束:
//   - Apply 必须同步、无副作用;changed=false 表示 state 未变化;
//   - Version 变化时缓存必须整体重放;
//   - View 只读取投影状态,不得推进状态。
type Projection interface {
	Name() string
	Version() int
	Apply(state any, ev Event) (next any, changed bool)
	View(state any) any
}

// projectionFailer 是投影的可选错误上报接口。
//
// Apply/View 的签名没有 error 返回值;跨 JSON 边界的实现(例如 bridge 的
// session.projection)可以暂存失败并通过这个接口上报。Project 在推进游标前
// 检查它:失败时原样返回错误、保留 last,下次 Project 会重试该事件,
// 而不是把失败当 changed=false 静默跳过整条事件。
type projectionFailer interface {
	ProjectionError() error
}

// batchApplier 是投影的可选批量接口。
//
// 跨边界的投影(TS)每折叠一条事件都要一次 JSON 往返;长会话首屏重放时,
// 「一次调用折叠一批」比「每条一次」少两个数量级的序列化开销。
// 实现方必须与逐条 Apply 等价:同样的输入序列得到同样的状态与 changed 结果。
type batchApplier interface {
	ApplyBatch(state any, events []Event) (next any, changed bool)
}

// ProjectionCheckpoint 是一份投影缓存的可持久化形状。
type ProjectionCheckpoint struct {
	Version int             `json:"version"`
	Last    uint64          `json:"last"`
	State   json.RawMessage `json:"state"`
}

// ProjectionCheckpointStore 是 Session 可选实现的检查点存储能力。
// jsonl provider 有它(落在会话目录下);内存 provider 没有,退化为每次重放。
type ProjectionCheckpointStore interface {
	LoadProjectionCheckpoint(name string) (ProjectionCheckpoint, bool, error)
	SaveProjectionCheckpoint(name string, cp ProjectionCheckpoint) error
}

// checkpointableProjection 是投影的可选声明:状态能经 JSON 往返保持类型不变,
// 可以安全地写入/读回检查点。没有显式声明的不写检查点(避免把 Go 结构体状态
// 写成 map 后读回类型不对)。
type checkpointableProjection interface {
	Checkpointable() bool
}

// ProjectionRegistry 是投影注册面与 (session, projection) 缓存。
//
// 缓存按 session id + projection 名隔离;每次 Project 只重放上次 seq 之后的事件。
type ProjectionRegistry struct {
	mu          sync.Mutex
	projections map[string]Projection
	cache       map[string]*projectionCache
}

type projectionCache struct {
	name    string
	version int
	last    uint64
	state   any
}

// NewProjectionRegistry 构造空投影注册表。
func NewProjectionRegistry() *ProjectionRegistry {
	return &ProjectionRegistry{
		projections: make(map[string]Projection),
		cache:       make(map[string]*projectionCache),
	}
}

// Register 注册投影;同名重复注册返回 EINVALID。
func (r *ProjectionRegistry) Register(p Projection) (contract.Dispose, error) {
	if p == nil {
		return nil, seamerr.New(seamerr.ErrInvalid, "session", "projection 不能为 nil", false)
	}
	name := p.Name()
	if name == "" {
		return nil, seamerr.New(seamerr.ErrInvalid, "session", "projection 的 Name 不能为空", false)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.projections[name]; ok {
		return nil, seamerr.New(seamerr.ErrInvalid, "session", "同名 projection 已注册: "+name, false)
	}
	r.projections[name] = p
	return func(context.Context) error {
		r.mu.Lock()
		delete(r.projections, name)
		for key, c := range r.cache {
			if c.name == name {
				delete(r.cache, key)
			}
		}
		r.mu.Unlock()
		return nil
	}, nil
}

// Project 对已注册投影重放缓存尾部并返回当前视图。
func (r *ProjectionRegistry) Project(s Session, name string) (any, error) {
	if name == "" {
		return nil, seamerr.New(seamerr.ErrInvalid, "session", "projection 名不能为空", false)
	}
	r.mu.Lock()
	_, ok := r.projections[name]
	r.mu.Unlock()
	if !ok {
		return nil, seamerr.Unimplemented("session", "projection 未注册: "+name)
	}

	events, err := s.Events(0, 0)
	if err != nil {
		return nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	// 注册/注销可能在读事件期间发生,拿到锁后重新确认。
	p, ok := r.projections[name]
	if !ok {
		return nil, seamerr.Unimplemented("session", "projection 未注册: "+name)
	}
	key := s.ID() + "\x00" + name
	c := r.cache[key]
	if c == nil || c.version != p.Version() {
		c = &projectionCache{name: name, version: p.Version()}
		r.cache[key] = c
		// 新进程首次投影:先尝试恢复该会话的检查点(版本一致才用)。
		if cpk, ok := p.(checkpointableProjection); ok && cpk.Checkpointable() {
			if store, ok := s.(ProjectionCheckpointStore); ok {
				if got, found, lerr := store.LoadProjectionCheckpoint(name); lerr == nil && found && got.Version == p.Version() {
					var st any
					if json.Unmarshal(got.State, &st) == nil {
						c.state = st
						c.last = got.Last
					}
				}
			}
		}
	}
	state := c.state
	var maxSeq uint64
	if n := len(events); n > 0 {
		maxSeq = events[n-1].Seq
	}
	// 检查点比会话现有事件还新(会话被截断或换了文件)?不可信,丢弃重来。
	if c.last > maxSeq {
		c.last = 0
		c.state = nil
		state = nil
	}
	startLast := c.last
	pending := make([]Event, 0, len(events))
	for _, ev := range events {
		if ev.Seq > c.last {
			pending = append(pending, ev)
		}
	}
	if batch, ok := p.(batchApplier); ok && len(pending) > 1 {
		next, changed := batch.ApplyBatch(state, pending)
		if f, ok := p.(projectionFailer); ok {
			if err := f.ProjectionError(); err != nil {
				c.state = state
				return nil, seamerr.Wrap(seamerr.ErrInternal, "session", "投影 "+name+" 批量处理事件失败", err)
			}
		}
		if changed {
			state = next
		}
		c.last = pending[len(pending)-1].Seq
	} else {
		for _, ev := range pending {
			next, changed := p.Apply(state, ev)
			if f, ok := p.(projectionFailer); ok {
				if err := f.ProjectionError(); err != nil {
					c.state = state
					return nil, seamerr.Wrap(seamerr.ErrInternal, "session", "投影 "+name+" 处理事件失败", err)
				}
			}
			if changed {
				state = next
			}
			c.last = ev.Seq
		}
	}
	c.state = state
	view := p.View(state)
	if f, ok := view.(projectionFailer); ok {
		if err := f.ProjectionError(); err != nil {
			return nil, seamerr.Wrap(seamerr.ErrInternal, "session", "投影 "+name+" 读取视图失败", err)
		}
	}
	// 只有真正推进了游标才写检查点;写失败只丢优化,不影响 Project 结果。
	if c.last != startLast {
		if cpk, ok := p.(checkpointableProjection); ok && cpk.Checkpointable() {
			if store, ok := s.(ProjectionCheckpointStore); ok {
				if raw, merr := json.Marshal(state); merr == nil {
					_ = store.SaveProjectionCheckpoint(name, ProjectionCheckpoint{
						Version: p.Version(), Last: c.last, State: raw,
					})
				}
			}
		}
	}
	return view, nil
}
