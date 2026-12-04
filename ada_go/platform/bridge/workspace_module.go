package bridge

// ada:workspace 的宿主实现:只读查询当前工作区与会话绑定。
//
// 工作区根属于宿主选择,脚本没有切换能力;输出只含 seam/workspace.Info,
// 绝不包含 Target.Host(与 workspace-helper 的边界一致)。

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/issueye/ada_go_v2/plugins/seam/workspace"
)

// workspaceInfoOutput 是 ada:workspace.info() 的稳定输出;binding 只在有绑定时出现。
type workspaceInfoOutput struct {
	Binding   string         `json:"binding,omitempty"`
	Current   workspace.Info `json:"current"`
	Workspace workspace.Info `json:"workspace"`
}

// hostWorkspaceInfo 返回当前工作区与会话绑定;绑定未知时直接报错,不静默回退。
func hostWorkspaceInfo(chain *workspace.Chain, ctx context.Context) (string, error) {
	if chain == nil {
		return "", fmt.Errorf("workspace 服务不可用:请挂载 seam-workspace 与 workspace provider")
	}
	svc, err := chain.Get()
	if err != nil {
		return "", err
	}
	current, err := svc.Current(ctx)
	if err != nil {
		return "", err
	}
	out := workspaceInfoOutput{Current: current, Workspace: current}
	if b, ok := workspace.BindingFrom(ctx); ok {
		bound, gerr := svc.Get(ctx, b.Workspace)
		if gerr != nil {
			return "", gerr
		}
		out.Binding = string(b.Workspace)
		out.Workspace = bound
	}
	body, err := json.Marshal(out)
	if err != nil {
		return "", fmt.Errorf("ada:workspace.info 编码失败: %w", err)
	}
	return string(body), nil
}

// hostWorkspaceList 返回已配置的工作区列表(只含 Info)。
func hostWorkspaceList(chain *workspace.Chain, ctx context.Context) (string, error) {
	if chain == nil {
		return "", fmt.Errorf("workspace 服务不可用:请挂载 seam-workspace 与 workspace provider")
	}
	svc, err := chain.Get()
	if err != nil {
		return "", err
	}
	list, err := svc.List(ctx)
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(list)
	if err != nil {
		return "", fmt.Errorf("ada:workspace.list 编码失败: %w", err)
	}
	return string(body), nil
}
