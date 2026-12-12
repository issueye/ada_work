# time-inject(当前时间注入)

每次模型调用前,把「当前时间」并入 system prompt 的第一条 system 消息。

## 它做什么

- 监听 `llm/request` waterfall(loader 侧优先级与 `context-inject` 同级),在请求离开之前追加一段:

```
## 当前时间
2026-11-27 18:36:05 星期五 UTC+08:00
```

- 时间每轮重新取,不会复用上一轮的值(重试/多步工具循环都拿到最新时间)。
- 用标题行作为去重标记:上一轮的注入段会被替换掉,不会叠加成好几段。
- 注入段在 system 消息里的**位置保持稳定**(原来在哪就放回哪),不会每轮往后漂。

## 为什么不是写会话事件

时间属于**派生数据**:它每轮都变,写进 append-only 的会话日志会让 replay/resume
读到过期的时钟,也会污染「模型可见事实」。与 `policy/context-inject` 同一口径:
只改写请求,不阻断、不落盘。

## 配置(preset 的 patch)

| 键 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `title` | string | `当前时间` | 段落标题,同时作为去重标记(`## <title>`) |
| `includeSeconds` | bool | `true` | 是否输出秒 |
| `utcOffsetMinutes` | number | 跟随机器 | 固定时区偏移,**东为正**(北京填 `480`)。钉死它可以让多机部署的模型看到同一时区 |

```json
"patch": { "time-inject": { "title": "当前时间", "utcOffsetMinutes": 480 } }
```

## 不变量

| 不变量 | 理由 |
|---|---|
| 只改写请求,不阻断 | 注入失败(请求形态不对)只放行,不能让整轮失败 |
| 只并进第一条 system | 多家 OpenAI 兼容端点对多条 system 的拼接方式不一致 |
| 不写 session | 时间不是会话事实 |
| 用 UTC 取数 + 手算偏移 | 不依赖 JS 引擎实现完整本地时区栈 |

## 接入与验证

```powershell
ada check plugins/time-inject                 # 清单 + 编译 + 能力
ada plan --preset presets/rpc-release.preset.json  # 看它是否进入装配顺序
ada inspect --preset presets/rpc-release.preset.json # 看它是否 active、waterfall 是否登记
```

插件目录放进 preset 的 `plugins` 扫描范围后,**重启机器人进程**才生效(装配只发生在进程启动时)。
