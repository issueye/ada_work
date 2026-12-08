package cli_test

// 框架自己的契约：解析形状、退出码口径、参数错与运行错的区别。
// 这几条一旦漂移，所有命令的错误文案与退出码会一起变，所以单独锁住。

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/cli"
)

func TestParseFlagsAndPositionals(t *testing.T) {
	p := cli.New(
		cli.Flag{Name: "-dest", HasValue: true},
		cli.Flag{Name: "-yes"},
		cli.Flag{Name: "-require-signature", Aliases: []string{"-require"}},
	)
	got, err := p.Parse([]string{"plugins/x", "-dest", "out", "-yes", "-require"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Positional) != 1 || got.Positional[0] != "plugins/x" {
		t.Fatalf("位置参数不对: %+v", got.Positional)
	}
	if got.String("-dest") != "out" {
		t.Fatalf("-dest 取值不对: %q", got.String("-dest"))
	}
	if !got.Has("-yes") || !got.Has("-require-signature") {
		t.Fatalf("布尔开关与别名没生效: %+v", got.Values)
	}
	if got.Has("-require") {
		t.Fatal("别名不应成为独立的键")
	}
}

func TestParseErrors(t *testing.T) {
	p := cli.New(cli.Flag{Name: "-dest", HasValue: true})
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"未知开关", []string{"-nope"}, "未知参数 -nope"},
		{"缺值", []string{"-dest"}, "-dest 缺少参数"},
		{"多余位置参数", []string{"a", "b"}, "多余的参数 b"},
	}
	for _, c := range cases {
		_, err := p.Parse(c.args, 1)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: 期望包含 %q，实际 %v", c.name, c.want, err)
		}
		if !errors.Is(err, cli.ErrUsage) {
			t.Fatalf("%s: 应被识别为用法错误", c.name)
		}
	}
}

func TestParamsInt(t *testing.T) {
	p := cli.New(cli.Flag{Name: "-rate-limit", HasValue: true})
	got, err := p.Parse([]string{"-rate-limit", "12"}, -1)
	if err != nil {
		t.Fatal(err)
	}
	n, err := got.Int("-rate-limit")
	if err != nil || n != 12 {
		t.Fatalf("整数解析不对: n=%d err=%v", n, err)
	}
	if n, err := got.Int("-missing"); err != nil || n != 0 {
		t.Fatalf("缺省应为 0: n=%d err=%v", n, err)
	}

	bad, err := p.Parse([]string{"-rate-limit", "x1"}, -1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bad.Int("-rate-limit"); err == nil || !errors.Is(err, cli.ErrUsage) {
		t.Fatalf("非整数应是用法错误: %v", err)
	}
}

// TestRunnerExitCodes 锁住三种结局：成功 0、运行失败 1、用法错误 2。
// 用法错误必须同时打出错误原因与总用法；运行失败只打原因，不打用法。
func TestRunnerExitCodes(t *testing.T) {
	p := cli.New(cli.Flag{Name: "-dest", HasValue: true})

	run := func(args []string, fn func(cli.Params) error) (code int, out, errOut string, usageCalled bool) {
		var o, e bytes.Buffer
		r := cli.Runner{Usage: func(w io.Writer) { usageCalled = true; fmt.Fprint(w, "用法表") }}
		code = r.Run(args, &o, &e, 1, p, func(params cli.Params, w, ew io.Writer) error {
			return fn(params)
		})
		return code, o.String(), e.String(), usageCalled
	}

	// 成功：0，无错误输出，不打断用法。
	code, _, errText, usageCalled := run([]string{"x", "-dest", "out"}, func(p cli.Params) error {
		if p.Positional[0] != "x" || p.String("-dest") != "out" {
			t.Fatalf("参数没传进命令: %+v", p)
		}
		return nil
	})
	if code != cli.ExitOK || errText != "" || usageCalled {
		t.Fatalf("成功应 0 且安静: code=%d err=%q usage=%v", code, errText, usageCalled)
	}

	// 运行失败：1，只打原因，不打印用法。
	code, _, errText, usageCalled = run([]string{"x"}, func(cli.Params) error {
		return errors.New("装配失败")
	})
	if code != cli.ExitFail || !strings.Contains(errText, "装配失败") || usageCalled {
		t.Fatalf("运行失败应 1 且不打用法: code=%d err=%q usage=%v", code, errText, usageCalled)
	}

	// 参数错（由命令判定，例如互斥）：2，打原因 + 用法。
	code, _, errText, usageCalled = run([]string{"x"}, func(cli.Params) error {
		return cli.Usagef("目录与 --preset 不能同时给出")
	})
	if code != cli.ExitUsage || !strings.Contains(errText, "不能同时给出") || !usageCalled {
		t.Fatalf("用法错误应 2 且打用法: code=%d err=%q usage=%v", code, errText, usageCalled)
	}

	// 解析阶段就失败（未知开关）：同样 2 + 用法。
	code, _, errText, usageCalled = run([]string{"-nope"}, func(cli.Params) error {
		t.Fatal("解析失败时不应执行命令")
		return nil
	})
	if code != cli.ExitUsage || !strings.Contains(errText, "未知参数 -nope") || !usageCalled {
		t.Fatalf("解析失败应 2 + 用法: code=%d err=%q usage=%v", code, errText, usageCalled)
	}
}
