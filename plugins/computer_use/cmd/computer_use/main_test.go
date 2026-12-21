package main

import "testing"

func TestResolveDesktopMode(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		env     string
		want    string
		wantErr bool
	}{
		{name: "默认使用私有虚拟桌面", want: "virtual"},
		{name: "环境变量可为交互桌面", env: "interactive", want: "interactive"},
		{name: "环境变量 real 别名", env: " REAL ", want: "real"},
		{name: "命令行覆盖环境变量", args: []string{"--desktop", "interactive"}, env: "virtual", want: "interactive"},
		{name: "等号形式参数", args: []string{"--desktop=virtual"}, env: "interactive", want: "virtual"},
		{name: "单横线等号形式", args: []string{"-desktop=interactive"}, want: "interactive"},
		{name: "非法环境变量报错", env: "remote", wantErr: true},
		{name: "非法命令行值报错", args: []string{"--desktop", "vnc"}, wantErr: true},
		{name: "--desktop 缺值报错", args: []string{"--desktop"}, wantErr: true},
		{name: "未知参数报错", args: []string{"--remote"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveDesktopMode(tc.args, tc.env)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("应报错，实际返回 %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("不应报错: %v", err)
			}
			if got != tc.want {
				t.Fatalf("模式=%q，期望 %q", got, tc.want)
			}
		})
	}
}
