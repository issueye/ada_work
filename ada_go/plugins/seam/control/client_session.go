package control

import (
	"strconv"
	"strings"
)

// JoinClientSessionID 把一个机器人 id 与它自己 RPC 会话 id 编成聚合网关上的
// 唯一会话 id。网关在所有 session.* 参数与 update 的 sessionId 里统一使用它，
// 客户端不需要在每次会话方法里再带 botId。
func JoinClientSessionID(botID int, sessionID string) string {
	return strconv.Itoa(botID) + ":" + sessionID
}

// SplitClientSessionID 是 JoinClientSessionID 的逆操作；缺少冒号或机器人 id
// 非法的旧式/裸会话 id 返回 false，由网关拒绝，避免误路由到任意机器人。
func SplitClientSessionID(key string) (botID int, sessionID string, ok bool) {
	left, right, found := strings.Cut(key, ":")
	if !found || left == "" || right == "" {
		return 0, "", false
	}
	id, err := strconv.Atoi(left)
	if err != nil || id <= 0 {
		return 0, "", false
	}
	return id, right, true
}
