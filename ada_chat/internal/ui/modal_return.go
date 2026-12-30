package ui

// 弹窗返回栈(UED 批3 IA):弹窗互切仍深度 ≤1(先关源、
// 再开目标,协调器单开),但互切前把来源记入栈;目标弹窗
// 顶部明示「‹ 返回<来源>」,点返回/Esc/遮罩/关闭键关掉
// 目标层后重开源弹窗,而不是直接落回对话区还要重走入口。
// 链式互切(队列→任务→轮次详情)逐层返回。程序化跳整页
// (打开会话/去对话/记忆页/看板)清栈,不假装还能返回。

// modalReturnEntry 是一层返回记录:Target 是当前弹窗 key,
// Source/Label 是来源弹窗 key 与人话名,Reopen 只置来源
// 开合字段(坐标等状态保留在宿主字段里,不重走入口折算)。
type modalReturnEntry struct {
	Target string
	Source string
	Label  string
	Reopen func()
}

// modalReturnCap 是栈深上限:防异常互切无限叠层,超限丢
// 最旧一层(最旧来源回不去,但当前层返回不受影响)。
const modalReturnCap = 8

// pushModalReturn 在互切前登记来源。调用方随后打开目标
// 弹窗(目标 open 辅助经 noteModalOpened 认领本层,不清栈)。
func (u *UI) pushModalReturn(target, source, label string, reopen func()) {
	if reopen == nil || target == "" || source == "" || target == source {
		return
	}
	if n := len(u.modalReturnStack); n > 0 {
		top := u.modalReturnStack[n-1]
		if top.Target == target && top.Source == source {
			u.modalReturnStack[n-1] = modalReturnEntry{
				Target: target, Source: source, Label: label, Reopen: reopen,
			}
			return
		}
	}
	u.modalReturnStack = append(u.modalReturnStack, modalReturnEntry{
		Target: target, Source: source, Label: label, Reopen: reopen,
	})
	if len(u.modalReturnStack) > modalReturnCap {
		u.modalReturnStack = u.modalReturnStack[len(u.modalReturnStack)-modalReturnCap:]
	}
}

// noteModalOpened 在弹窗 open 辅助里调用:栈顶正等这个
// 目标(互切打开)则保留整栈;否则是全新入口打开,旧栈
// 已失效清掉,不让新弹窗顶部冒出过期的「返回」。
func (u *UI) noteModalOpened(key string) {
	if n := len(u.modalReturnStack); n > 0 &&
		u.modalReturnStack[n-1].Target == key {
		return
	}
	u.modalReturnStack = nil
}

// clearModalReturn 清空返回栈(跳整页/回对话时)。
func (u *UI) clearModalReturn() {
	u.modalReturnStack = nil
}

// modalReturnLabelFor 返回目标弹窗顶部的返回来源名;
// 栈顶不是这个目标时空串(不展示返回键)。
func (u *UI) modalReturnLabelFor(key string) string {
	if n := len(u.modalReturnStack); n > 0 &&
		u.modalReturnStack[n-1].Target == key {
		return u.modalReturnStack[n-1].Label
	}
	return ""
}

// popModalReturn 弹出目标弹窗的返回层并重开源弹窗;
// 无匹配层返回 false(普通关闭)。
func (u *UI) popModalReturn(key string) bool {
	n := len(u.modalReturnStack)
	if n == 0 || u.modalReturnStack[n-1].Target != key {
		return false
	}
	entry := u.modalReturnStack[n-1]
	u.modalReturnStack = u.modalReturnStack[:n-1]
	if entry.Reopen != nil {
		entry.Reopen()
	}
	return true
}

// closeModalOrReturn 是自绘关闭键(Bare 弹窗标题行 X 等)
// 的关闭口径:先关本层,再按返回栈重开源弹窗;无返回层
// 就是普通关闭。与壳层 Esc/遮罩/返回键同一语义。
func (u *UI) closeModalOrReturn(key string, closeFn func()) {
	if closeFn != nil {
		closeFn()
	}
	u.popModalReturn(key)
}
