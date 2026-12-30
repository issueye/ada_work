package ui

// confirm_inline.go 是不可逆动作的统一内联确认口径
// (UED 批2):重新生成/丢弃旁聊/删单条消息/撤回排队/
// 停止子代理都不再一击生效,也不叠确认弹窗(深度≤1)——
// 第一次点击只武装确认态,原地变出「确认…/取消」,
// 第二次点确认才执行。武装态单槽(同时只确认一件事)
// 且 15 秒过期,免得隔很久再点被当成确认。

import (
	"strconv"
	"time"
)

// inlineConfirmWindow 是武装态有效期:超时自动解除,
// 下一次点击重新武装而不是直接执行。
const inlineConfirmWindow = 15 * time.Second

// armInlineConfirm 武装 key 的确认态(替换之前的武装)。
func (u *UI) armInlineConfirm(key string) {
	u.inlineConfirmKey = key
	u.inlineConfirmAt = time.Now()
}

// confirmArmed 报告 key 是否处于未过期的武装态;
// 过期顺手清除。
func (u *UI) confirmArmed(key string) bool {
	if u.inlineConfirmKey != key || key == "" {
		return false
	}
	if time.Since(u.inlineConfirmAt) > inlineConfirmWindow {
		u.clearInlineConfirm()
		return false
	}
	return true
}

// clearInlineConfirm 解除武装态(取消/执行后调用)。
func (u *UI) clearInlineConfirm() {
	u.inlineConfirmKey = ""
	u.inlineConfirmAt = time.Time{}
}

// 各不可逆动作的确认键:带对象坐标,武装态不会串到
// 另一条消息/另一个子代理上。
func regenConfirmKey(sessionID, msgID int) string {
	return "regen:" + strconv.Itoa(sessionID) + ":" + strconv.Itoa(msgID)
}

func deleteMsgConfirmKey(sessionID, msgID int) string {
	return "delmsg:" + strconv.Itoa(sessionID) + ":" + strconv.Itoa(msgID)
}

func discardSideConfirmKey(sessionID int) string {
	return "discard-side:" + strconv.Itoa(sessionID)
}

func withdrawConfirmKey(envID string) string {
	return "withdraw:" + envID
}

func stopSubConfirmKey(sessionID, turnID int, callID string) string {
	return "stopsub:" + strconv.Itoa(sessionID) + ":" +
		strconv.Itoa(turnID) + ":" + callID
}
