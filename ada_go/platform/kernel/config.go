package kernel

import "github.com/issueye/ada_go_v2/platform/kernel/contract"

// Config 的定义已迁入 contract 契约包;别名保证现有调用方零改动。
type Config = contract.Config

// NewConfig 用原始 map 构造配置;通常由内核在装配时调用。
var NewConfig = contract.NewConfig
