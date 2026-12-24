# host-modules

宿主模块注册表的基础设施插件:提供 kernel 服务 `host.modules`
(`ada_jsrt/pluginhost.Registry`),供贡献者注册 `ada:*` 宿主模块、
供 bridge 按清单 host 白名单裁剪并 dispatch。

实现住在 `platform/hostmod`(L2 基础设施,同 bridge/assemble 的定位),
本目录只有清单与本文。第一批注册的样板模块:`ada:env`
(pluginhost 自带)、`ada:sched`(`platform/sched` 自带)。
新宿主模块的准入见 `docs/plugin-authoring.md` 的「宿主模块反转注册」。
