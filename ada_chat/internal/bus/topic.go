package bus

import (
	"strconv"
	"strings"
)

// 主题语法（见 docs/message-bus.md §5.1）：
//
//	topic   := segment *( "/" segment )
//	segment := 1..32 字符，[a-z0-9_.-]；别名段 @me/@team/@session 是例外
//	filter  := topic 中可含 + 或 #；# 必须是最后一段且独占一段
//
// 主题寻址用稳定 id（bot/12/inbox），显示名只进正文；改名不会让订阅失效。

// 别名只由宿主展开，broker 只接受规范主题。
const (
	AliasMe      = "@me"
	AliasTeam    = "@team"
	AliasSession = "@session"
)

// Normalize 统一大小写。MQTT 的主题通常区分大小写，但本机场景里
// 大小写写错是最常见的输入错误，统一小写能把它变成幂等。
func Normalize(topic string) string { return strings.ToLower(topic) }

// Split 校验并拆出一段主题或过滤器；filter 允许 +/#，topic 不允许。
func Split(s string, filter bool) ([]string, error) {
	if s == "" {
		return nil, Invalid("主题不能为空")
	}
	if len(s) > DefaultLimits().MaxTopicLen {
		// 用调用方的 Limits 会更准确，但主题长度上限是语法常量；
		// 这里保持 DefaultLimits 以避免把 Limits 穿进每个纯函数。
		return nil, Limit("主题超过 %d 字符", DefaultLimits().MaxTopicLen)
	}
	segs := strings.Split(s, "/")
	if len(segs) > DefaultLimits().MaxTopicDepth {
		return nil, Limit("主题最多 %d 层", DefaultLimits().MaxTopicDepth)
	}
	for i, seg := range segs {
		if seg == "" {
			return nil, Invalid("主题第 %d 段为空", i+1)
		}
		if len(seg) > DefaultLimits().MaxSegmentLen {
			return nil, Limit("主题段超过 %d 字符", DefaultLimits().MaxSegmentLen)
		}
		if seg == "+" {
			if !filter {
				return nil, Invalid("发布主题不能含通配符")
			}
			continue
		}
		if seg == "#" {
			if !filter {
				return nil, Invalid("发布主题不能含通配符")
			}
			if i != len(segs)-1 {
				return nil, Invalid("# 必须是最后一段")
			}
			continue
		}
		for _, r := range seg {
			switch {
			case r >= 'a' && r <= 'z':
			case r >= 'A' && r <= 'Z':
			case r >= '0' && r <= '9':
			case r == '_' || r == '.' || r == '-':
			default:
				return nil, Invalid("主题段 %q 含非法字符 %q", seg, r)
			}
		}
	}
	return segs, nil
}

// ValidateTopic 校验一条发布主题：规范、无通配、无别名。
func ValidateTopic(topic string) error {
	if strings.ContainsAny(topic, "@") {
		return Invalid("发布主题必须已展开别名")
	}
	_, err := Split(topic, false)
	return err
}

// ValidateFilter 校验一条订阅过滤器：规范、无别名。
func ValidateFilter(filter string) error {
	if strings.ContainsAny(filter, "@") {
		return Invalid("订阅过滤器必须已展开别名")
	}
	_, err := Split(filter, true)
	return err
}

// ExpandAliases 把过滤器/主题里的 @me、@team 换成本人 id。
// @session 在 v1 不暴露会话级主题，按未实现拒绝；未知 @ 段直接非法。
//
// me/team 为 0 表示调用方没有该身份。
func ExpandAliases(s string, me, team int) (string, error) {
	if !strings.Contains(s, "@") {
		return s, nil
	}
	segs := strings.Split(s, "/")
	for i, seg := range segs {
		if seg == "" || !strings.HasPrefix(seg, "@") {
			continue
		}
		switch seg {
		case AliasMe:
			if me <= 0 {
				return "", Denied("%s 需要机器人身份", AliasMe)
			}
			segs[i] = strconv.Itoa(me)
		case AliasTeam:
			if team <= 0 {
				return "", Denied("%s 需要项目组身份", AliasTeam)
			}
			segs[i] = strconv.Itoa(team)
		case AliasSession:
			return "", Unimplemented("%s 在 v1 不暴露会话级主题", AliasSession)
		default:
			return "", Invalid("未知别名 %q", seg)
		}
	}
	return strings.Join(segs, "/"), nil
}

// Match 判断一条规范主题是否命中过滤器。filter 必须已校验、已展开别名。
func Match(filter, topic string) bool {
	f := strings.Split(filter, "/")
	t := strings.Split(topic, "/")
	i := 0
	for ; i < len(f); i++ {
		if f[i] == "#" {
			return true
		}
		if i >= len(t) {
			return false
		}
		if f[i] != "+" && f[i] != t[i] {
			return false
		}
	}
	return i == len(t)
}

// InboxTopic 返回一个机器人的私有 inbox 主题。
func InboxTopic(botID int) string { return "bot/" + strconv.Itoa(botID) + "/inbox" }

// OutboxTopic 返回一个机器人的公告主题。
func OutboxTopic(botID int) string { return "bot/" + strconv.Itoa(botID) + "/outbox" }

// TeamChatTopic 返回一个项目组的聊天主题。
func TeamChatTopic(teamID int) string { return "team/" + strconv.Itoa(teamID) + "/chat" }
