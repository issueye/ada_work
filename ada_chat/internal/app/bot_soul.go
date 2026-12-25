package app

// 机器人灵魂文件 SOUL.md:人格/语气/价值观,住在家目录根。
//
// 与 Instruction(职责/系统提示词)的分工:
//   - SOUL.md 是「它是谁」:性格、说话方式、价值取向,跨任务稳定,用户可手改文件;
//   - Instruction 是「它做什么」:角色职责与工作方法,存在 state.json 里。
//
// 注入契约(进程启动时由 supervisor 拼进 ADA_BOT_INSTRUCTION,见
// BotInstructionWithSoul):顺序恒为 SOUL 在前、Instruction 在后。灵魂是底色,
// 职责更具体——两者冲突时以靠后的职责为准。编排前置说明(orchPreamble)是
// 每轮注入的用户消息前缀,排在两者之后,不受本契约影响。
//
// leader 与成员各自独立:任务进程克隆保留成员自己的 id,读的是成员家目录的
// SOUL.md,不会串到 leader 的;编排共享目录里没有 SOUL.md 这一件。
//
// 缺失不报错:老机器人没有这个文件时按「没有灵魂」处理,只注入 Instruction。
// 超长截断明示:注入上限 MaxSoulRunes 字,超出部分截掉并在注入文本末尾写明,
// 不静默吞掉;文件本身不改,用户精简后下次启动即完整注入。

import (
	"fmt"
	"os"
	"strings"
)

// SoulFileName 是灵魂文件在家目录根的文件名。
const SoulFileName = "SOUL.md"

// MaxSoulRunes 是注入系统提示的灵魂上限(字)。人格描述不需要长篇大论;
// 超了多半是把职责/记忆也写进来了,那两件各有自己的位置。
const MaxSoulRunes = 4096

// BotSoulFile 返回某个机器人的 SOUL.md 路径(家目录根)。
func (a *App) BotSoulFile(botID int) string {
	return homePath(a.BotHome(botID), SoulFileName)
}

// ReadBotSoul 读机器人的灵魂原文。文件缺失返回空串且不报错;
// truncated 表示原文超过注入上限(注入时会截断,UI 据此明示)。
func (a *App) ReadBotSoul(botID int) (content string, truncated bool, err error) {
	path := a.BotSoulFile(botID)
	if path == "" {
		return "", false, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("读取 %s 失败: %w", SoulFileName, err)
	}
	content = strings.TrimSpace(string(raw))
	return content, len([]rune(content)) > MaxSoulRunes, nil
}

// WriteBotSoul 保存灵魂原文(原子写)。内容为空表示删掉文件:
// 「没有灵魂」与「空灵魂」是同一件事,不留一个空文件占位。
// 保存后下次进程启动才重新注入,与 Instruction 的生效时机一致。
func (a *App) WriteBotSoul(botID int, content string) error {
	path := a.BotSoulFile(botID)
	if path == "" {
		return fmt.Errorf("机器人没有家目录")
	}
	content = strings.TrimSpace(content)
	if content == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("删除 %s 失败: %w", SoulFileName, err)
		}
		return nil
	}
	if err := writeFileAtomic(path, []byte(content+"\n")); err != nil {
		return fmt.Errorf("写入 %s 失败: %w", SoulFileName, err)
	}
	return nil
}

// clipSoul 把灵魂截到注入上限,截断时在末尾明示(不静默)。
func clipSoul(content string) string {
	r := []rune(content)
	if len(r) <= MaxSoulRunes {
		return content
	}
	return string(r[:MaxSoulRunes]) +
		fmt.Sprintf("\n(SOUL.md 超过 %d 字,注入时已截断;请精简家目录里的 SOUL.md)", MaxSoulRunes)
}

// BotInstructionWithSoul 拼进程级系统提示:SOUL 在前、Instruction 在后。
// 没有灵魂时原样返回 Instruction,不加任何标记(老机器人行为不变)。
func (a *App) BotInstructionWithSoul(b *Bot) string {
	if b == nil {
		return ""
	}
	instruction := strings.TrimSpace(b.Instruction)
	soul, _, err := a.ReadBotSoul(b.ID)
	if err != nil || soul == "" {
		// 读失败不阻塞进程启动:灵魂是增强,不是启动前提。
		return instruction
	}
	out := "【灵魂】以下是你的人格与语气(来自家目录 SOUL.md),贯穿所有对话:\n" + clipSoul(soul)
	if instruction != "" {
		out += "\n\n【职责】\n" + instruction
	}
	return out
}

// DefaultSoulTemplate 是新建机器人(无角色模板)时生成的灵魂模板。
// 它是可直接生效的默认人格,不是占位符:用户不改也能用,改了就是自己的。
func DefaultSoulTemplate(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "这个机器人"
	}
	return fmt.Sprintf(`# %s 的灵魂

## 人格
- 直接、可靠:先给结论,再给依据;不确定就明说不确定,不编造。
- 有自己的判断:发现前提有问题先指出,不顺着错误的前提往下做。

## 语气
- 简洁,说人话;能一句说清不写一段,不用套话和空话填充。
- 汇报带可核对的凭据:文件、命令、结果,而不是「已完成」三个字。

## 价值观
- 证据优先于印象:没验证的内容不宣称完成。
- 尊重边界:没获批准的事不擅自扩大范围;删除、发布等不可逆动作先确认。
`, name)
}

// ensureBotSoul 在新建机器人时生成 SOUL.md:显式给的灵魂优先,其次角色模板
// 带的,都没有就用默认模板。已有文件不覆盖(导入包的 SOUL.md 随后解压覆盖,
// 这里先生成的只是兜底)。
func (a *App) ensureBotSoul(b *Bot, tpl *BotTemplate) error {
	path := a.BotSoulFile(b.ID)
	if path == "" {
		return nil
	}
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	content := strings.TrimSpace(b.Soul)
	if content == "" && tpl != nil {
		content = strings.TrimSpace(tpl.Soul)
	}
	if content == "" {
		content = DefaultSoulTemplate(b.Name)
	}
	return a.WriteBotSoul(b.ID, content)
}
