# 全栈示例:检查工具 → bus → 右侧面板

最小全栈插件示例:agent 侧检查工具 `fullstack_check` 产出规则/结果列表,
经 `ada:host` invoke `bus.publish` 发到 `topic/fullstack-check/result`,
桌面侧 `panel.right` 面板订阅渲染。它与
`plugin_scaffold shape=fullstack id=fullstack-check` 的生成物同源
(桥接测试逐文件比对),改模板必须同步这里。

试用:把本目录复制到机器人家目录 `plugins/`(或用 plugin_scaffold
直接生成),调 `plugin_activate` 动态装配(权限面需用户同意时先等桌面
插件列表同意再调一次),下一轮让机器人调用 `fullstack_check`,
结果列表出现在对话区右侧信息栏。

---

# fullstack-check

检查面板示例:检查类工具产出结果列表,经 bus 发到右侧面板

由 `plugin_scaffold`(形态 fullstack,落点 private 机器人(家目录,只给当前机器人))生成。改哪里看各文件里的中文注释。

## 下一步

1. 校验:`ada check "examples/fullstack-check"`(清单 + 编译 + 能力);
2. 调 `plugin_activate(dir="examples/fullstack-check")` 动态装配 agent 侧工具(权限面需用户同意时先等桌面插件列表同意再调一次);右侧面板由桌面收到激活通知后自动重扫装载;
3. 面板在对话区右侧信息栏(`panel.right`),标题「检查面板示例」;
4. 让机器人调用 `fullstack_check`,结果列表应出现在面板里(主题 `topic/fullstack-check/result`)。

## 约定

- 注释用中文,标识符用英文;一个插件只做一件事;
- 跨插件协作走服务或事件,不 import 别的插件包;
- secret 不进 config/日志,按名字走 `ada:secrets`。
