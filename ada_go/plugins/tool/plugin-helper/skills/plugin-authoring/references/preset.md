# preset 格式(组合数据)

preset 是「装哪些插件目录、启用哪些、每个插件的参数怎么覆盖」的数据文件。
**新建插件不用改 preset**:`plugin_scaffold` 落到五级扫描层、`plugin_activate`
动态装配即可(见 `references/manifest.md` §6)。本文件只在你要改一份已有
preset、或排查「为什么这个插件没被装配」时读。不要为了验证自己新建一份
preset 或回放文件——单目录 `ada check`/`--smoke` 已替代(见 SKILL §六)。

## 1. 只有 5 个字段,未知字段严格拒绝

```json
{
  "name": "agent-release",
  "plugins": ["../plugins", "../data/plugins"],
  "enable": ["host-modules", "seam-tools", "my-helper"],
  "disable": ["git-helper"],
  "patch": {
    "my-helper": { "maxItems": 50, "assetPath": "E:/data/asset.bin" }
  }
}
```

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `name` | string | ✅ | kebab-case(`^[a-z0-9][a-z0-9-]*$`) |
| `plugins` | string[] | ✅ 非空 | 插件**目录**列表(集合目录,逐个子目录找 `plugin.json`);相对路径**相对 preset 文件所在目录**解析,不是相对 cwd、不是相对工作区 |
| `enable` | string[] | 否 | 候选**白名单**:写了就只有名单里的 id 进入装配,其余清单直接不进候选集;不写 = 目录里全部进入 |
| `disable` | string[] | 否 | **黑名单**:名单里的插件标记 disabled(默认不启用,宿主运行期可再打开);可与 enable 同时出现(enable=收下,disable=默认关) |
| `patch` | object | 否 | `插件 id → 配置对象`,深合并进该插件的 `config`(对象递归合并,其余值覆盖),最终作为 `apply(ctx, config)` 的第二参到达 |

- 解析是严格的(`DisallowUnknownFields`):自创字段(如 `enableList`)直接
  报 `EPRESET: 解析失败: json: unknown field ...`,不会被忽略。
- `enable`/`disable`/`patch` 里的 id 必须能在 `plugins` 目录里找到,
  否则报 `EPRESET: enable 指向不存在的插件 "x"`(disable/patch 同理);
  静默忽略会让作者以为配置生效了,所以一律报错。重复 id 也报错。
- 同一个插件 id 在多个目录出现 → 报错,不能靠后写的覆盖先写的。
- patch 只能覆盖 `config`,不能改 id/kind/inject/provide——那些是插件
  身份与依赖图,改了就不是同一个插件了。
- **相对路径有两个基准,不要混**:`plugins[]` 相对 **preset 文件
  所在目录**(上表);而 patch 里 config 的资源路径(如
  `llm-replay` 的 `path`、`fs-local` 的 `workspace`)是插件运行时
  按进程 cwd 解析的,宿主装配前会切到**装配基目录**(从 preset
  目录向上找到 `go.mod` 或 `.ada-base` 的目录),所以示例 preset
  里这类路径按仓库根/包根书写(如 `examples/agent/replay.jsonl`)。
  写错基准的症状:插件目录找得到但资源文件找不到,或反过来。

## 2. patch → config 怎么到达插件

```ts
export function apply(ctx, config) {
  const maxItems = typeof config?.maxItems === "number" ? config.maxItems : 20
  // config 缺省/字段缺失时用代码内默认值,不要假设 patch 一定写了
}
```

- 清单里**不要**写 `config` 默认值表来当参数面:参数属于 preset patch;
  代码里对每个字段做类型兜底(上面写法),patch 写错类型不该让装配崩。
- 没有配置 schema 校验:patch 写了插件不认识的键不会报错,插件自己忽略。
  所以字段名拼错是静默失效——改完 patch 用工具实际跑一次确认生效。
- secret 不进 patch/config:按名从 `ada:secrets` 取(见 `references/ts-api.md`)。
- assets 形态的运行时路径就走这里:`patch: {"<id>": {"assetPath": "<宿主下载后的绝对路径>"}}`,
  见 `references/manifest.md` §3 assets 行。

## 3. 用 plugin_preset 改,不要手写整份

改已有 preset 用 `plugin_preset` 工具(参数见 SKILL §四工具表):
`action=add/remove` 改 `plugins` 目录列表,`enable/disable` 改名单。
它会拒绝把不在扫描层的目录写进 preset(那是绕装配的路,见 SKILL §四)。

## 4. 校验一份 preset

```powershell
# 在 ada_go 目录执行;--preset 校验整份组合能不能装配,不拼最小集、不能 --smoke
go run ./cmd/ada check --preset <preset文件>
go run ./cmd/ada plan --preset <preset文件>     # 装配顺序与 pending 清单
```

输出判读见 SKILL §六判读表。桌面实际启动哪份 preset 由宿主决定
(发布包是 `rpc-release`),插件作者不要靠改 preset 让自己的插件生效——
落扫描层 + `plugin_activate` 才是正路。
