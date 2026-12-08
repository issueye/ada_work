// Package cli 是 ada 命令行的小框架：参数解析、用法与退出码的统一口径。
//
// 它只回答三个问题，不碰任何业务：
//   - 这条命令收到的是哪些位置参数与哪些开关（Parser）；
//   - 参数不对时怎么报（ErrUsage → 打印错误 + 用法 + 退出码 2）；
//   - 跑完怎么把结果变成退出码（Exit 常量与 Fail）。
//
// 归属：L2 基础设施里「宿主适配器共用的命令映射机制」。它不含领域语义——
// 不知道 plugin/preset/install 是什么，只认识字符串、开关与退出码。具体命令
// 仍在 platform/host/cli（装配类）与 platform/install/cli（安装类）里。
//
// 为什么需要它：抽出来之前，两个 cli 包各自手写「遍历 args、`-x` 取下一个值、
// 遇到未知参数就打错误 + usage + return 2」，同一形状重复了二十多次，且
// 每加一条命令就再抄一遍。参数形状是数据（Flag 表），不该是控制流。
package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
)

// 退出码。三个值就是全部约定，命令实现只能返回它们之一。
const (
	// ExitOK 表示成功。
	ExitOK = 0
	// ExitFail 表示计划不可执行、装配/校验失败之类的运行期错误。
	ExitFail = 1
	// ExitUsage 表示用法错误：参数不合法，命令根本没开始干活。
	ExitUsage = 2
)

// ErrUsage 是「参数错误」的哨兵：命令实现返回它，Run 负责打错误、打用法、
// 返回 ExitUsage。用哨兵而不是到处 return 2，是为了让「参数错」与「运行失败」
// 在类型上分开——两者对用户的意义完全不同。
var ErrUsage = errors.New("用法错误")

// UsageError 是带原因的参数错误；它的 Error 就是给用户看的那句话。
type UsageError struct {
	// Message 是拼好的中文原因，例如「-dest 缺少目录参数」。
	Message string
}

func (e *UsageError) Error() string { return e.Message }

// Is 让 errors.Is(err, ErrUsage) 对 UsageError 成立，调用方不必区分两种形状。
func (e *UsageError) Is(target error) bool { return target == ErrUsage }

// Usagef 构造一个参数错误。
func Usagef(format string, args ...any) error {
	return &UsageError{Message: fmt.Sprintf(format, args...)}
}

// Flag 是一个开关的声明。名字带前导短横线（与命令行一致，如 "-dest"）。
type Flag struct {
	// Name 是命令行上写的形式，必须带前导 "-"，例如 "-dest"。
	Name string
	// HasValue 为真表示这个开关后面必须跟一个值（"-dest <目录>"）；
	// 为假表示它是布尔开关（"-yes"）。
	HasValue bool
	// Aliases 是同一开关的其它写法，例如 "--preset" 与 "-preset"。
	Aliases []string
}

// Parser 把一段参数解析成位置参数与开关取值。
//
// 它刻意只做「按声明分类」这一件事：类型转换、默认值、互斥校验仍由命令自己
// 表达（那些是命令的语义，不是框架的）。这样框架不会为了通用性发明 DSL。
type Parser struct {
	flags []Flag
}

// New 用一组开关声明创建 Parser。名字重复视为编程错误，在 Add 时就会暴露。
func New(flags ...Flag) *Parser { return &Parser{flags: flags} }

// Params 是解析结果。
type Params struct {
	// Values 按开关的「规范名」存值；布尔开关存 "true"。
	Values map[string]string
	// Positional 是按出现顺序保留的位置参数。
	Positional []string
}

// Has 报告某个开关是否出现（布尔开关用它，带值开关也可以用）。
func (p Params) Has(name string) bool {
	_, ok := p.Values[name]
	return ok
}

// String 取开关的值；没出现时返回空串。
func (p Params) String(name string) string { return p.Values[name] }

// Int 取开关的整数值；没出现时返回 0，出现但不是整数时报参数错误。
func (p Params) Int(name string) (int, error) {
	raw, ok := p.Values[name]
	if !ok {
		return 0, nil
	}
	n := 0
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c < '0' || c > '9' {
			return 0, Usagef("%s 必须是整数", name)
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}

// Parse 解析 args。未知开关、缺值、多余位置参数都返回 UsageError。
//
// overflow 决定位置参数是否允许超过 maxPositional；命令用 maxPositional
// 表达「我这条命令只收一个目录」，不必自己数。
func (p *Parser) Parse(args []string, maxPositional int) (Params, error) {
	out := Params{Values: map[string]string{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			if maxPositional >= 0 && len(out.Positional) >= maxPositional {
				return Params{}, Usagef("多余的参数 %s", a)
			}
			out.Positional = append(out.Positional, a)
			continue
		}
		flag, ok := p.lookup(a)
		if !ok {
			return Params{}, Usagef("未知参数 %s", a)
		}
		if !flag.HasValue {
			out.Values[flag.Name] = "true"
			continue
		}
		if i+1 >= len(args) {
			return Params{}, Usagef("%s 缺少参数", a)
		}
		out.Values[flag.Name] = args[i+1]
		i++
	}
	return out, nil
}

// lookup 按规范名或别名找到声明。
func (p *Parser) lookup(name string) (Flag, bool) {
	for _, f := range p.flags {
		if f.Name == name {
			return f, true
		}
		for _, a := range f.Aliases {
			if a == name {
				return f, true
			}
		}
	}
	return Flag{}, false
}

// Runner 把「解析 → 执行 → 退出码」串起来：参数错打错误与用法并返回 2，
// 运行失败返回 1，其余 0。命令实现只返回 error（或 nil），不再自己数退出码。
type Runner struct {
	// Usage 打印总用法。为 nil 时参数错误只打错误本身。
	Usage func(io.Writer)
}

// Run 执行一条命令。
//
// fn 收到解析好的参数与两个 writer；它返回 *UsageError/ErrUsage 表示参数错误，
// 其它非 nil 表示运行失败。返回值就是进程退出码。
func (r Runner) Run(args []string, out, errOut io.Writer,
	maxPositional int, p *Parser, fn func(Params, io.Writer, io.Writer) error) int {
	params, err := p.Parse(args, maxPositional)
	if err == nil {
		err = fn(params, out, errOut)
	}
	if err == nil {
		return ExitOK
	}
	fmt.Fprintln(errOut, err)
	if errors.Is(err, ErrUsage) {
		if r.Usage != nil {
			r.Usage(errOut)
		}
		return ExitUsage
	}
	return ExitFail
}
