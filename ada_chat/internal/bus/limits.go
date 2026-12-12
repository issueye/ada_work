package bus

import "time"

// Limits 是总线的全部上限。数值与 docs/message-bus.md §8.1 一致；
// 集中在一处是为了让「改一个数」有唯一的落点，也方便测试用更小的夹具。
type Limits struct {
	MaxTextRunes  int
	MaxAttrs      int
	MaxAttrKey    int
	MaxAttrValue  int
	MaxAttrsBytes int

	MaxTopicLen   int
	MaxTopicDepth int
	MaxSegmentLen int

	MaxSubsPerBot    int
	MaxSubsPerPlugin int
	MaxSubsTotal     int
	MaxFanout        int
	MaxWhere         int

	MaxQueueMessages int
	MaxQueueBytes    int
	MaxHostBytes     int
	MaxDrainMessages int
	MaxDrainRunes    int
	MessageTTL       time.Duration
	DigestWindow     time.Duration

	AutoPerSubPerMin  int
	AutoPerBotPerMin  int
	AutoPerHostPerMin int

	PublishPerMin int
	PublishBurst  int

	MaxRecent int
	SubMaxTTL time.Duration
}

// DefaultLimits 返回设计里的默认值。
func DefaultLimits() Limits {
	return Limits{
		MaxTextRunes:  64 << 10,
		MaxAttrs:      12,
		MaxAttrKey:    32,
		MaxAttrValue:  200,
		MaxAttrsBytes: 2 << 10,

		MaxTopicLen:   128,
		MaxTopicDepth: 8,
		MaxSegmentLen: 32,

		MaxSubsPerBot:    8,
		MaxSubsPerPlugin: 8,
		MaxSubsTotal:     64,
		MaxFanout:        32,
		MaxWhere:         4,

		MaxQueueMessages: 200,
		MaxQueueBytes:    1 << 20,
		MaxHostBytes:     16 << 20,
		MaxDrainMessages: 20,
		MaxDrainRunes:    32 << 10,
		MessageTTL:       30 * time.Minute,
		DigestWindow:     5 * time.Second,

		AutoPerSubPerMin:  3,
		AutoPerBotPerMin:  6,
		AutoPerHostPerMin: 20,

		PublishPerMin: 60,
		PublishBurst:  20,

		MaxRecent: 200,
		SubMaxTTL: 24 * time.Hour,
	}
}
