package hostui

// modal.go 是弹窗全局互斥协调器(UI v2 批3 S1-3):全窗同一
// 时刻只开一个模态弹窗(深度≤1 由机制保证,不靠各调用点
// 自觉),后来者排队不丢,当前关闭后依次打开。宿主 18 个
// 弹窗壳、审批异步弹窗与插件 Modal/AlertDialog(AskForm)
// 都走同一队列:宿主经 modalPush 申请,插件经 ada_tsx 的
// ModalGate 申请,两边共用本协调器实例。
//
// 优先级:破坏性确认与阻塞 agent 的审批/提问是 ModalHigh,
// 排队时插到普通弹窗之前——普通弹窗开着时不抢占(不叠加、
// 不打断正在填的表单),但也不会被后来的一串普通弹窗饿死。
// 反向防饿死:普通弹窗每等过 2 次放行有效优先级 +1,与新
// 到的高优先级同级后按申请顺序先到先开,不会被高优先级
// 无限插队。
//
// 线程:只在 UI 线程调用(申请/释放都来自帧与 retained
// 回调),不加锁;grant 回调同步执行,调用方在里面置开合
// 信号即可,不得在 grant 里再申请同一个 id。

// ModalPriority 是弹窗排队优先级。
type ModalPriority int

const (
	// ModalNormal 是普通弹窗(编辑、查看类)。
	ModalNormal ModalPriority = iota
	// ModalHigh 是破坏性确认与阻塞 agent 的审批/提问:
	// 排队插到普通弹窗之前,但不抢占已打开的弹窗。
	ModalHigh
)

type modalRequest struct {
	id       string
	priority ModalPriority
	seq      int
	waits    int // 已等过的放行次数(防饿死老化)
	grant    func()
}

// ModalCoordinator 是单开+排队的弹窗协调器。零值可用。
type ModalCoordinator struct {
	active string // 当前已放行的弹窗 id;空表示无
	queue  []*modalRequest
	seq    int
}

// Request 申请打开 id:无弹窗开着时立即同步 grant 并返回
// true;否则入队返回 false,轮到时调用 grant。同 id 重复
// 申请(已开着或已排队)不重复入队,返回是否已开着。
func (m *ModalCoordinator) Request(id string, priority ModalPriority, grant func()) bool {
	if m.active == id {
		return true
	}
	for _, r := range m.queue {
		if r.id == id {
			return false
		}
	}
	m.seq++
	m.queue = append(m.queue, &modalRequest{
		id: id, priority: priority, seq: m.seq, grant: grant,
	})
	if m.active == "" {
		// 无弹窗开着立即放行队首(通常就是刚申请的;
		// grant 回调里同步释放的边缘下队列也可能先有
		// 等待者,按优先级放行不卡死)。
		m.grantNext()
	}
	return m.active == id
}

// Release 释放 id:若它是当前开着的弹窗,关后放行队首
// (同步 grant);若它还在排队则撤下申请(等价 Cancel)。
// 非当前且未排队的 id 无操作。返回是否放行了下一个。
func (m *ModalCoordinator) Release(id string) bool {
	if m.active != id {
		m.Cancel(id)
		return false
	}
	m.active = ""
	return m.grantNext()
}

// Cancel 撤下排队中的申请(弹窗在轮到前被程序关闭);
// 已开着的弹窗不受影响,要关它走 Release。
func (m *ModalCoordinator) Cancel(id string) {
	for i, r := range m.queue {
		if r.id == id {
			m.queue = append(m.queue[:i], m.queue[i+1:]...)
			return
		}
	}
}

// Active 返回当前开着的弹窗 id(无则空串)。
func (m *ModalCoordinator) Active() string { return m.active }

// Queued 返回排队中的弹窗 id(按申请顺序,供测试/诊断)。
func (m *ModalCoordinator) Queued() []string {
	out := make([]string, 0, len(m.queue))
	for _, r := range m.queue {
		out = append(out, r.id)
	}
	return out
}

// grantNext 放行队首:有效优先级高者先,同级先申请先开。
func (m *ModalCoordinator) grantNext() bool {
	if len(m.queue) == 0 {
		return false
	}
	best := 0
	for i, r := range m.queue {
		if effectivePriority(r) > effectivePriority(m.queue[best]) ||
			(effectivePriority(r) == effectivePriority(m.queue[best]) &&
				r.seq < m.queue[best].seq) {
			best = i
		}
	}
	next := m.queue[best]
	m.queue = append(m.queue[:best], m.queue[best+1:]...)
	for _, r := range m.queue {
		r.waits++
	}
	m.active = next.id
	if next.grant != nil {
		next.grant()
	}
	return true
}

// effectivePriority 是老化后的有效优先级:每等过 2 次
// 放行 +1,封顶高优先级档——普通弹窗等满 2 次与高优先级
// 同级按申请顺序先开,高优先级自身老化不拉开差距。
func effectivePriority(r *modalRequest) int {
	eff := int(r.priority) + r.waits/2
	if eff > int(ModalHigh) {
		eff = int(ModalHigh)
	}
	return eff
}
