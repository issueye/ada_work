package ui

import (
	"testing"
)

func TestSplitMermaid(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []markdownSegment
	}{
		{
			name: "no fence",
			src:  "普通正文。\n\n第二段。",
			want: []markdownSegment{{text: "普通正文。\n\n第二段。"}},
		},
		{
			name: "text then diagram",
			src:  "先看图:\n\n```mermaid\nflowchart LR\n  A --> B\n```\n\n后面还有。",
			want: []markdownSegment{
				{text: "先看图:\n\n"},
				{mermaid: "flowchart LR\n  A --> B"},
				{text: "\n后面还有。"},
			},
		},
		{
			name: "only diagram",
			src:  "```mermaid\nsequenceDiagram\n  A->>B: hi\n```\n",
			want: []markdownSegment{{mermaid: "sequenceDiagram\n  A->>B: hi"}},
		},
		{
			name: "two diagrams",
			src:  "```mermaid\nflowchart LR\n A-->B\n```\n中间\n```mermaid\npie\n \"a\": 1\n```",
			want: []markdownSegment{
				{mermaid: "flowchart LR\n A-->B"},
				{text: "中间\n"},
				{mermaid: "pie\n \"a\": 1"},
			},
		},
		{
			name: "unclosed keeps code fence",
			src:  "说明\n```mermaid\nflowchart LR\n  A -->",
			want: []markdownSegment{
				{text: "说明\n"},
				{text: "```mermaid\nflowchart LR\n  A -->"},
			},
		},
		{
			name: "case and spaces",
			src:  "   ```Mermaid\nflowchart LR\n  A --> B\n   ```",
			want: []markdownSegment{{mermaid: "flowchart LR\n  A --> B"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := splitMermaid(tc.src)
			if len(got) != len(tc.want) {
				t.Fatalf("段数 = %d, want %d: %+v", len(got), len(tc.want), got)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("第 %d 段 = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestLayoutMermaid(t *testing.T) {
	sc, err := layoutMermaid("flowchart LR\n  A[开始] --> B[结束]", 640)
	if err != nil {
		t.Fatalf("排版失败: %v", err)
	}
	if sc == nil || sc.Width <= 0 || sc.Height <= 0 {
		t.Fatalf("场景尺寸不对: %+v", sc)
	}
	// 再次调用命中缓存,结果相同。
	sc2, err := layoutMermaid("flowchart LR\n  A[开始] --> B[结束]", 640)
	if err != nil || sc2 != sc {
		t.Fatalf("缓存没有命中: %v %p %p", err, sc, sc2)
	}
	// 坏图返回错误,且错误被缓存(第二次仍返回错误,不会重试)。
	if _, err := layoutMermaid("这不是一张图", 640); err == nil {
		t.Fatal("坏图应返回错误")
	}
	if _, err := layoutMermaid("这不是一张图", 640); err == nil {
		t.Fatal("坏图错误应被缓存")
	}
}
