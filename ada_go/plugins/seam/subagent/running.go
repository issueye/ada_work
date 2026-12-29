package subagent

// 运行中子代理注册表(批3):同步/异步派发都在 Registry 里登记
// 一条活跃运行,宿主据此 steer(给运行中/排队子代理发消息)、
// 单独停止、列活跃清单。注册表只在进程内:进程重启后为空,
// 旧卡片不冒充运行中(桌面按中断残留处理)。
//
// steer 送达口径不假成功:子会话已建且后端登记了注入端点时
// 真正 append 进子会话,返回 delivered(子代理下一步组装时
// 读到);还在排队等并发槽/子会话未建时先排入 pending,返回
// queued,后端建好子会话后 flush;找不到活跃运行(已结束/
// 未登记)返回错误,调用方明示失败,不静默丢。

import (
	"fmt"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// ActiveInfo 是一条活跃子代理运行的只读投影(控制层/宿主展示)。
type ActiveInfo struct {
	HandleID        string `json:"handleId"`
	ParentSessionID string `json:"parentSessionId"`
	ChildSessionID  string `json:"childSessionId,omitempty"`
	Agent           string `json:"agent,omitempty"`
	Description     string `json:"description,omitempty"`
	Async           bool   `json:"async,omitempty"`
	// State:queued 已登记未建子会话(等并发槽),running 子会话已建在跑。
	State     string    `json:"state"`
	StartedAt time.Time `json:"startedAt"`
}

// SteerDelivery 是 steer 的送达状态:delivered 已写入子会话,
// queued 已排入待子会话建好后写入。失败走 error,不占枚举。
type SteerDelivery string

const (
	SteerDelivered SteerDelivery = "delivered"
	SteerQueued    SteerDelivery = "queued"
)

// activeRun 是一条活跃运行的内部状态:cancel 停它,steer 是
// 后端登记的子会话注入端点(子会话建好后才有),pending 是
// 子会话未建时排入的 steer 文本。
type activeRun struct {
	info    ActiveInfo
	cancel  func()
	steer   func(text string) error
	pending []string
}

// UniqueHandle 把调用方给的基底(通常是模型工具调用 id)
// 唯一化成运行句柄:调用 id 只在单次响应内唯一,跨步/跨轮
// 可重复(上游空 id 时合成 id 更会每轮重演),直接当句柄会
// 让后派发的运行 Track 撞号被静默丢弃、先结束者注销后它
// 还在跑却 steer 不到(EINVAL 不在运行中)。序号只增不复用,
// 句柄随 details.handle 透传给宿主寻址,宿主不许拿卡片 id
// 代替。base 为空时用 "subagent"。
func (r *Registry) UniqueHandle(base string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "subagent"
	}
	if r == nil {
		return base
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handleSeq++
	return fmt.Sprintf("%s#%d", base, r.handleSeq)
}

// Track 登记一条活跃运行并返回注销函数(运行结束时调用,
// 幂等)。handle 为空时不登记、返回空注销——没有句柄的运行
// 本来就无法被 steer/stop 寻址,不假装登记。同一 handle 已
// 登记时不覆盖(先登记者拥有注销权),返回空注销。
func (r *Registry) Track(info ActiveInfo, cancel func()) func() {
	info.HandleID = strings.TrimSpace(info.HandleID)
	if r == nil || info.HandleID == "" {
		return func() {}
	}
	if info.State == "" {
		info.State = "queued"
	}
	if info.StartedAt.IsZero() {
		info.StartedAt = time.Now().UTC()
	}
	r.mu.Lock()
	if r.active == nil {
		r.active = make(map[string]*activeRun)
	}
	if _, exists := r.active[info.HandleID]; exists {
		r.mu.Unlock()
		return func() {}
	}
	run := &activeRun{info: info, cancel: cancel}
	r.active[info.HandleID] = run
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		if cur, ok := r.active[info.HandleID]; ok && cur == run {
			delete(r.active, info.HandleID)
		}
		r.mu.Unlock()
	}
}

// BindChild 是后端建好子会话后登记注入端点:状态转 running,
// 返回排队期积压的 steer 文本由后端依次写入子会话(写失败
// 后端明示进结果,不静默丢)。handle 未登记时返回 nil——
// 后端可先 Track 再 BindChild(直连 API 派发)。
func (r *Registry) BindChild(handleID, childSessionID string, steer func(text string) error) []string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	run := r.active[strings.TrimSpace(handleID)]
	if run == nil {
		return nil
	}
	// 已绑到别的子会话的条目不许被后到者劫持(旧句柄撞号
	// 残留):覆盖注入端点会把 steer 送进错误子会话。续派
	// 同一子会话 child 相同,照常重绑。
	if run.info.ChildSessionID != "" && childSessionID != "" &&
		run.info.ChildSessionID != childSessionID {
		return nil
	}
	run.info.ChildSessionID = childSessionID
	run.info.State = "running"
	run.steer = steer
	pending := run.pending
	run.pending = nil
	return pending
}

// findActive 找活跃运行:子会话 id 精确匹配优先(它由后端
// 建会话时绑定,不会撞号),handle 兜底但已绑子会话与目标
// 不一致时不认——句柄撞号/卡片 id 代替句柄时宁可明示未
// 送达,不把消息送进别的子代理。调用方持锁。
func (r *Registry) findActive(handleID, childSessionID string) *activeRun {
	c := strings.TrimSpace(childSessionID)
	if c != "" {
		for _, run := range r.active {
			if run.info.ChildSessionID == c {
				return run
			}
		}
	}
	if h := strings.TrimSpace(handleID); h != "" {
		if run := r.active[h]; run != nil {
			if c == "" || run.info.ChildSessionID == "" ||
				run.info.ChildSessionID == c {
				return run
			}
		}
	}
	return nil
}

// Steer 给运行中/排队子代理发一条消息。delivered 表示已写
// 入子会话(下一步读到),queued 表示已排入待子会话建好后
// 写入;找不到活跃运行或注入端点报错时返回错误——已结束
// 的子代理走续派/续聊,不在这里假装送达。
func (r *Registry) Steer(handleID, childSessionID, text string) (SteerDelivery, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", seamerr.New(seamerr.ErrInvalid, "subagent", "steer 消息不能为空", false)
	}
	if r == nil {
		return "", seamerr.New(seamerr.ErrUnimplemented, "subagent", "子代理注册表不可用", false)
	}
	r.mu.Lock()
	run := r.findActive(handleID, childSessionID)
	if run == nil {
		r.mu.Unlock()
		return "", seamerr.New(seamerr.ErrInvalid, "subagent",
			"该子代理不在运行中(已结束或未登记),消息未送达;已结束可续派/续聊", false)
	}
	if run.steer == nil {
		run.pending = append(run.pending, text)
		r.mu.Unlock()
		return SteerQueued, nil
	}
	steer := run.steer
	r.mu.Unlock()
	if err := steer(text); err != nil {
		return "", err
	}
	return SteerDelivered, nil
}

// Stop 单独停止一条活跃运行(取消其运行 ctx)。返回是否真
// 找到并取消;已结束/未登记返回 false,不假成功。停止的
// 最终状态由运行本身收尾上报(stopped),这里只发取消。
func (r *Registry) Stop(handleID, childSessionID string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	run := r.findActive(handleID, childSessionID)
	r.mu.Unlock()
	if run == nil || run.cancel == nil {
		return false
	}
	run.cancel()
	return true
}

// Active 列活跃运行;parentSessionID 非空时只列该父会话的。
// 按开始时刻升序(派发序),供宿主面板/头部与注册表对账。
func (r *Registry) Active(parentSessionID string) []ActiveInfo {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []ActiveInfo
	for _, run := range r.active {
		if parentSessionID != "" && run.info.ParentSessionID != parentSessionID {
			continue
		}
		out = append(out, run.info)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].StartedAt.Before(out[j-1].StartedAt); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
