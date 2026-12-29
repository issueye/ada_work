// Package bot 拥有机器人进程生命周期的宿主侧:每个工作目录一个 RPC agent 进程,
// 该目录下的所有机器人共用它。agent 运行时是宿主提供的外部可执行文件。
package bot

import "github.com/issueye/ada_go_v2/plugins/seam/control"

// Env names shared with the runtime process. 它是宿主告诉 agent「你是谁、在哪个
// 工作目录」的身份契约;供应商与 RPC 参数另由设置写入。
// 单源在 seam/control 词表(批 4):supervisor 注入、bridge 白名单、
// ada_go 装配与 TS 消费都引用同一份,这里只留宿主侧短名别名。
const (
	EnvName        = control.BotEnvName
	EnvModel       = control.BotEnvModel
	EnvInstruction = control.BotEnvInstruction
	EnvWorkspace   = control.BotEnvWorkspace
	// EnvPermission 是机器人权限档位（read-only / workspace-write /
	// danger-full-access），agent 在装配前据此设置沙箱模式与 fs 策略。
	EnvPermission = control.BotEnvPermission
	// EnvPlannerModel/EnvExecutorModel 是模型分工:规划/审查与批量
	// 执行子任务的模型,空表示跟随 EnvModel。
	EnvPlannerModel  = control.BotEnvPlannerModel
	EnvExecutorModel = control.BotEnvExecutorModel
	// EnvTurnTokenBudget 是单轮 token 预算(下沉批B):十进制
	// 整数,0=不限;policy/turn-budget 的进程级默认,逐轮
	// Meta 投影正数时优先。
	EnvTurnTokenBudget = control.BotEnvTurnTokenBudget
)
