package ui

// 卡顿修复批 4(帧节奏):全局 1 秒 tick。
//
// 批 4 前状态条/任务页/任务弹窗/轮次详情/会话弹窗/审批
// 各自一条 1 秒定时链,相位互不相同,全开时错峰叠加约
// 3 个全帧/秒(每帧整窗折算推桥)。现合并为一条:任一
// 实时面在帧内声明 wantLiveTick,全局只排一个 After;
// 到点帧里各面照常折算,桥快照等值跳过(批 2),只有
// 真变化的桥下发。无实时面声明时不续链自然停;已排的
// 一拍最多多跑一帧,不清零重排(清零会让相位漂移、
// 多面交替开关时反而多排)。
//
// 审批倒计时/状态条用时同为秒级粒度,1 秒全局节拍不
// 降实时性;流式正文靠批 4 的 75ms 攒批 flush 触发帧,
// 不靠 tick 拾取。

import (
	"time"

	"ada_chat/internal/hostui"
)

// liveTickInterval 是全局实时 tick 节拍(与批 4 前各链一致)。
const liveTickInterval = time.Second

// wantLiveTick 声明本帧有秒级实时面(状态条/任务/弹窗/
// 审批倒计时等)。全局链未到期不重排,到期/未排才排下
// 一拍;同帧多面声明只排一次。
func (u *UI) wantLiveTick(c *hostui.Context) {
	now := c.Now()
	if !u.liveTickAt.IsZero() && now.Before(u.liveTickAt) {
		return
	}
	u.liveTickAt = now.Add(liveTickInterval)
	u.liveTickSchedules++
	c.After(liveTickInterval)
}
