// Package builtins 是宿主共用的内置 Go 插件注册表与 caps 接线;host/cli 与 host/server 共享。
package builtins

//go:generate go run ../../../scripts/tools/hostmod-gen -root ../../..

import (
	"github.com/issueye/ada_go_v2/platform/assemble"
	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/plugin"
	controlgo "github.com/issueye/ada_go_v2/plugins/core/agent-control"
	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	approvalgate "github.com/issueye/ada_go_v2/plugins/policy/approval-gate"
	auditlog "github.com/issueye/ada_go_v2/plugins/policy/audit-log"
	capsgate "github.com/issueye/ada_go_v2/plugins/policy/caps-gate"
	completionaudit "github.com/issueye/ada_go_v2/plugins/policy/completion-audit"
	fsindextouch "github.com/issueye/ada_go_v2/plugins/policy/fs-index-touch"
	fsobserve "github.com/issueye/ada_go_v2/plugins/policy/fs-observe"
	fsredact "github.com/issueye/ada_go_v2/plugins/policy/fs-redact"
	fssandbox "github.com/issueye/ada_go_v2/plugins/policy/fs-sandbox"
	llmretry "github.com/issueye/ada_go_v2/plugins/policy/llm-retry"
	reasoningbudget "github.com/issueye/ada_go_v2/plugins/policy/reasoning-budget"
	robotdispatch "github.com/issueye/ada_go_v2/plugins/policy/robot-dispatch"
	robottoolface "github.com/issueye/ada_go_v2/plugins/policy/robot-tool-face"
	secretsguard "github.com/issueye/ada_go_v2/plugins/policy/secrets-guard"
	shellguard "github.com/issueye/ada_go_v2/plugins/policy/shell-guard"
	shellobserve "github.com/issueye/ada_go_v2/plugins/policy/shell-observe"
	shellredact "github.com/issueye/ada_go_v2/plugins/policy/shell-redact"
	tooldiscipline "github.com/issueye/ada_go_v2/plugins/policy/tool-discipline"
	toolexposure "github.com/issueye/ada_go_v2/plugins/policy/tool-exposure"
	turnbudget "github.com/issueye/ada_go_v2/plugins/policy/turn-budget"
	validationguide "github.com/issueye/ada_go_v2/plugins/policy/validation-guide"
	workspaceguard "github.com/issueye/ada_go_v2/plugins/policy/workspace-guard"
	approvalcli "github.com/issueye/ada_go_v2/plugins/provider/approval-cli"
	approvaldeny "github.com/issueye/ada_go_v2/plugins/provider/approval-deny"
	askcli "github.com/issueye/ada_go_v2/plugins/provider/ask-cli"
	capsstatic "github.com/issueye/ada_go_v2/plugins/provider/caps-static"
	fslocal "github.com/issueye/ada_go_v2/plugins/provider/fs-local"
	openai "github.com/issueye/ada_go_v2/plugins/provider/llm-openai"
	replay "github.com/issueye/ada_go_v2/plugins/provider/llm-replay"
	promptsprovider "github.com/issueye/ada_go_v2/plugins/provider/prompts"
	sandboxnone "github.com/issueye/ada_go_v2/plugins/provider/sandbox-none"
	secretsenv "github.com/issueye/ada_go_v2/plugins/provider/secrets-env"
	sessionjsonl "github.com/issueye/ada_go_v2/plugins/provider/session-jsonl"
	memory "github.com/issueye/ada_go_v2/plugins/provider/session-memory"
	shelllocal "github.com/issueye/ada_go_v2/plugins/provider/shell-local"
	subagentlocal "github.com/issueye/ada_go_v2/plugins/provider/subagent-local"
	workspacelocal "github.com/issueye/ada_go_v2/plugins/provider/workspace-local"
	seamapproval "github.com/issueye/ada_go_v2/plugins/seam/approval"
	seamask "github.com/issueye/ada_go_v2/plugins/seam/ask"
	seamfs "github.com/issueye/ada_go_v2/plugins/seam/fs"
	seamhost "github.com/issueye/ada_go_v2/plugins/seam/host"
	seamllm "github.com/issueye/ada_go_v2/plugins/seam/llm"
	seamsandbox "github.com/issueye/ada_go_v2/plugins/seam/sandbox"
	seamsecrets "github.com/issueye/ada_go_v2/plugins/seam/secrets"
	seamsession "github.com/issueye/ada_go_v2/plugins/seam/session"
	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
	seamsubagent "github.com/issueye/ada_go_v2/plugins/seam/subagent"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
	seamworkspace "github.com/issueye/ada_go_v2/plugins/seam/workspace"
	imghelper "github.com/issueye/ada_go_v2/plugins/tool/img-helper"
)

// Plugins 返回编译进宿主的内置 Go 插件注册表;第三方 Go 插件仍需宿主编译时注册,这里只放仓库内置的参考实现。
func Plugins() map[string]func() contract.Plugin {
	return map[string]func() contract.Plugin{
		"host-modules":     hostmod.Plugin,
		"seam-llm":         seamllm.Plugin,
		"llm-replay":       replay.Plugin,
		"llm-openai":       openai.Plugin,
		"seam-prompts":     promptsprovider.Plugin,
		"seam-tools":       seamtools.Plugin,
		"agent-loop":       agentloop.Plugin,
		"agent-control":    controlgo.Plugin,
		"approval-gate":    approvalgate.Plugin,
		"audit-log":        auditlog.Plugin,
		"llm-retry":        llmretry.Plugin,
		"seam-host":        seamhost.Plugin,
		"seam-fs":          seamfs.Plugin,
		"fs-local":         fslocal.Plugin,
		"fs-sandbox":       fssandbox.Plugin,
		"seam-workspace":   seamworkspace.Plugin,
		"workspace-local":  workspacelocal.Plugin,
		"workspace-guard":  workspaceguard.Plugin,
		"seam-shell":       seamshell.Plugin,
		"shell-local":      shelllocal.Plugin,
		"shell-guard":      shellguard.Plugin,
		"seam-sandbox":     seamsandbox.Plugin,
		"sandbox-none":     sandboxnone.Plugin,
		"seam-approval":    seamapproval.Plugin,
		"seam-ask":         seamask.Plugin,
		"approval-deny":    approvaldeny.Plugin,
		"approval-cli":     approvalcli.Plugin,
		"ask-cli":          askcli.Plugin,
		"seam-session":     seamsession.Plugin,
		"session-memory":   memory.Plugin,
		"session-jsonl":    sessionjsonl.Plugin,
		"seam-subagent":    seamsubagent.Plugin,
		"subagent-local":   subagentlocal.Plugin,
		"caps-static":      capsstatic.Plugin,
		"seam-secrets":     seamsecrets.Plugin,
		"secrets-env":      secretsenv.Plugin,
		"secrets-guard":    secretsguard.Plugin,
		"caps-gate":        capsgate.Plugin,
		"fs-redact":        fsredact.Plugin,
		"fs-observe":       fsobserve.Plugin,
		"fs-index-touch":   fsindextouch.Plugin,
		"shell-redact":     shellredact.Plugin,
		"shell-observe":    shellobserve.Plugin,
		"img-helper":       imghelper.Plugin,
		"reasoning-budget": reasoningbudget.Plugin,
		"completion-audit": completionaudit.Plugin,
		"robot-dispatch":   robotdispatch.Plugin,
		"robot-tool-face":  robottoolface.Plugin,
		"tool-discipline":  tooldiscipline.Plugin,
		"turn-budget":      turnbudget.Plugin,
		"validation-guide": validationguide.Plugin,
		"tool-exposure":    toolexposure.Plugin,
	}
}

// ApplyAutoGrants 把清单 caps/trust 灌进提供 "caps" 服务的插件配置。
//
// 这样 caps-gate 会优先用注入的 Broker;preset 里手写的 grants 仍会保留(并集)。
func ApplyAutoGrants(manifests []*plugin.Manifest) error {
	grants, err := AutoGrants(manifests)
	if err != nil {
		return err
	}
	for _, m := range manifests {
		provides := false
		for _, name := range m.Provide {
			if name == "caps" {
				provides = true
				break
			}
		}
		if !provides {
			continue
		}
		if m.Config == nil {
			m.Config = map[string]any{}
		}
		merged := map[string][]string{}
		if existing, ok := m.Config["grants"].(map[string][]string); ok {
			for k, v := range existing {
				merged[k] = append(merged[k], v...)
			}
		}
		for plugin, list := range grants {
			merged[plugin] = append(merged[plugin], list...)
		}
		m.Config["grants"] = merged
	}
	return nil
}

// AutoGrants 从清单 caps/trust 生成授权表(失败即返回错误)。
func AutoGrants(manifests []*plugin.Manifest) (map[string][]string, error) {
	broker := caps.NewBroker(nil)
	if err := assemble.GrantManifests(broker, manifests); err != nil {
		return nil, err
	}
	return broker.Snapshot(), nil
}
