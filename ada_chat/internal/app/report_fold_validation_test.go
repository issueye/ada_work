package app

import (
	"strings"
	"testing"
)

// 验证折叠摘要口径(深色设计稿):计数+干净命令标签,原始命令
// 的 env/cd 前缀不截断进折叠行,完整命令留在展开证据行。
func TestValidationFoldSummaryLabels(t *testing.T) {
	r := &ExecReport{Validation: []string{
		`run_shell $env:PATH="C:\go\bin;$env:PATH"; go test ./...（通过）：ok`,
		"run_shell cd ada_chat && go vet ./...（通过）：ok",
		"run_shell GOFLAGS=-count=1 go test ./internal/ui/（通过）：ok",
	}}
	summary, tone, lines, show := ValidationFold(r, &Message{})
	want := "3 项全部通过 · go test ./... · go vet ./... · go test ./internal/ui/"
	if !show || tone != ReportToneMuted || summary != want {
		t.Fatalf("验证摘要不符:\n got %q tone=%d show=%v\nwant %q", summary, tone, show, want)
	}
	if strings.Contains(summary, "$env:") || strings.Contains(summary, "cd ") {
		t.Fatalf("摘要不应带原始命令前缀: %q", summary)
	}
	// 展开行保留完整原始命令,可追溯。
	if len(lines) != 3 || !strings.Contains(lines[0], "$env:PATH=") {
		t.Fatalf("展开证据行应保留完整命令: %v", lines)
	}
	// 失败行同样只报计数+失败命令标签。
	r = &ExecReport{Validation: []string{
		"run_shell go test ./...（失败）：FAIL",
		"run_shell go vet ./...（通过）：ok",
	}}
	summary, tone, _, _ = ValidationFold(r, &Message{})
	if summary != "1 项验证失败 · go test ./..." || tone != ReportToneError {
		t.Fatalf("失败摘要不符: %q tone=%d", summary, tone)
	}
	// 标签去重限量:同命令多项只报一次,超出以「等」收尾。
	r = &ExecReport{Validation: []string{
		"go test ./...（通过）", "go test ./...（通过）",
		"go vet ./...（通过）", "go build ./...（通过）",
		"npm run test（通过）", "cargo test（通过）",
	}}
	summary, _, _, _ = ValidationFold(r, &Message{})
	if summary != "6 项全部通过 · go test ./... · go vet ./... · go build ./... · 等" {
		t.Fatalf("去重限量摘要不符: %q", summary)
	}
}
