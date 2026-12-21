# computer_use

独立进程 computer_use（Windows 桌面自动化），通过公共 `ada_chat/procplugin`
双向 RPC 与 ada_chat 通讯。可执行文件：`cmd/computer_use` → `computer_use.exe`。

## 能力

- `computer.displays` / `computer.screenshot`：显示器枚举、整屏/区域截图（返回
  base64 图片，模型工具侧以 image block 呈现）。
- `computer.mouse.move` / `mouse.click` / `mouse.scroll`：SetCursorPos + mouse_event。
- `computer.keyboard.type` / `keyboard.key`：SendInput Unicode / 组合键。
- `computer.uia.list`：通过 Windows UI Automation 的 ControlViewWalker 读取控件树
  （名称、控件类型、AutomationId、类名、坐标、可用/离屏状态）。
- `computer.window.list` / `window.click` / `window.type`：枚举顶层窗口；
  PostMessage WM_LBUTTONDOWN/WM_CHAR 做后台输入，不移动用户光标、不抢焦点。
- `computer.script.run`：按步骤执行上述方法（1–100 步，带整体脚本记录）。
- `computer.history.list` / `history.clear` / `script.list`：查看最近的进程内操作
  记录和脚本，供 `computer_use` 独立窗口（ada_go/plugins/ui/computer-use）显示。

## 协议

hello.methods 公布的接口前缀是 `computer.`；host 侧映射成 `host.computer.*`。
`procplugin` 负责进程启动、hello 握手、方法调用和按需重启。

## 安全边界

- 仅支持 Windows；非 Windows 返回明确错误。
- 后台窗口消息只适用于接受 WM_* 消息的 Win32 控件，不是所有现代应用都响应。
- 操作记录只在当前进程内保存（最近 300 条），进程重启后清空。
- screenshot 使用者应只在授权场景下调用；此独立进程本身不做旧 computer-guard
  的按会话审批（旧 computer-helper 及其 preset 消费者已移除）。
