# 版本与引擎约束(version)

> 配套 [plugin-kernel-design.md](plugin-kernel-design.md) §9.2(清单)、§12.4(bundle)、§17(里程碑)。

## 1. 范围

```
platform/version/   semver 解析、比较与约束(`>= > <= < = !=`)
platform/plugin/    清单新增 engines(只认 "ada")
platform/bundle/    bundle 新增 engine;ExpandWithOptions 传入宿主版本做校验
ada_plugin/         清单 provideVersions / inject.versions 形状(与 ada_t 共用)
platform/assemble/  plan 期服务版本判定 + 装配期注册版本核对
```

## 2. 语法

- 版本号:`2.0.0`、`v2.0.0`、`2.0.0-beta.1`(必须三段,预发布段按 semver 排序);
- 约束:`>=2.0.0`、`>2.0.0`、`<=2.0.0`、`<2.0.0`、`=2.0.0`、`==2.0.0`、`!=2.0.0`;
  裸版本等价于 `=`;
- **不支持** `^`/`~`、范围并集(`||`)、通配与多约束组合——出现即报错,不做「尽量理解」。

## 3. 使用

清单(`plugin.json`):

```json
{ "id": "p", "version": "0.1.0", "kind": "go", "engines": { "ada": ">=2.0.0" } }
```

bundle(`ada.bundle.json`):

```json
{ "name": "base", "engine": ">=2.0.0", "entries": [ ... ] }
```

展开时传入宿主版本:

```go
manifests, warnings, err := p.ExpandWithOptions(bundle.ExpandOptions{HostVersion: "2.1.0"})
```

- 清单 `engines` 与 bundle `engine` 都在展开期校验;
- `HostVersion` 为空时**跳过版本校验**(离线/测试场景),生产宿主应提供;
- 校验失败是可读错误(包含约束与宿主版本)。

## 4. 偏差与边界

1. **没有范围组合**:`^`/`~`/`||`/通配一律拒绝;需要时由调用方拆成多条约束分别判断。
2. **宿主版本由调用方提供**:没有从构建信息自动推导(`ada version` 命令未实现)。
3. **清单只认 `ada`**:其它 engine 名(如 `node`)会在校验期报错;跨生态约束尚未设计。
4. **预发布段比较是简化 semver**:数字段与字符串段按 semver 规则排序,但没有「预发布只匹配同段」的语义细节。
5. 安装(install)尚未校验 engines;只在组合展开期生效。

## 5. 测试矩阵

| 场景 | 用例 |
|---|---|
| 解析/比较(含预发布、v 前缀) | `version.TestParseAndCompare` |
| 约束运算符与非法形式 | `version.TestConstraints` |
| Satisfy 的可读错误 | `version.TestSatisfy` |
| 清单 engines 校验 | `plugin.TestEngines` |
| bundle engine + 插件 engines + HostVersion 为空 | `bundle.TestEngineChecks` |
| 非法 engine 解析期拒绝 | `bundle.TestEngineInvalid` |
| 服务版本形状/旧清单兼容 | `ada_plugin.TestServiceVersionShape*`、`plugin.TestServiceVersionManifestParse` |
| plan 兼容/不兼容/可选/非法 | `assemble.TestPlanServiceVersion*`、`TestPlanOptionalVersionMismatchWarnsAsMissing`、`TestPlanInvalidVersionDeclarationBlocks` |
| 不半启动/注册版本核对回滚 | `assemble.TestUpVersionMismatchMountsNothing`、`TestUpRegisteredVersionMismatchRollsBack` |
| 约束→内核门控投影 | `version.TestConstraintMajorProjection`、`loader.TestVersionProjection` |

## 6. 下一步

1. `ada version`/构建信息注入宿主版本。
2. install 阶段校验 engines(与 trust/签名一起)。
3. 约束组合(多约束 AND)与 `^`/`~` 的显式等价展开。
4. 清单里其它 engine(如 `moejs`)的约束命名空间。

## 7. 服务版本(provideVersions / inject.versions)

插件 P1 件二。服务是字符串契约,版本约束走清单声明、装配计划判定:

```json
{
  "id": "fs-local", "version": "0.3.0", "kind": "go",
  "provide": ["fs"], "provideVersions": { "fs": "2.1.0" },
  "inject": { "required": ["sandbox"], "optional": ["telemetry"],
              "versions": { "sandbox": ">=1.0.0", "telemetry": "<3.0.0" } }
}
```

- **形状向后兼容**:两个新字段都是可选映射(`provideVersions`:服务名 → semver;
  `inject.versions`:服务名 → 约束串,语法同 §2),旧清单不写即行为不变。
  未声明 `provideVersions` 的服务按默认 **1.0.0** 计(与内核注册默认主版本 1 对齐);
  未声明约束 = 不约束版本。
- **键必须已声明**:`provideVersions` 的键须在 `provide` 里、`inject.versions`
  的键须在 `inject.required/optional` 里;未知键、非法 semver、非法约束
  (含 `^`/`~` 等不支持形式)在清单校验期报错,代码构造的清单在 plan 期以
  `invalid-version` 阻断——坏声明不被当成「无约束」放行。
- **必需依赖不兼容 → 阻断**:plan 报 `version-mismatch`,点名消费者、服务、
  提供者、提供版本与要求约束;消费者及级联下游不进装配顺序,`Up` 一个插件
  都不挂载(不半启动、不静默降级到不兼容版本)。
- **可选依赖不兼容 → 告警并按缺失处理**:plan 告警点名提供版本与约束,
  不建立顺序边;运行时内核门控同样不把不兼容版本递给消费者
  (见下条投影)。插件须按「该服务不存在」写代码,这正是 optional 的语义。
- **运行时第二道(粗粒度)**:内核只认整数主版本。loader 把约束下界投影为
  `contract.Inject.MinVersion`、上界投影为 `MaxVersion`(不含;加法字段,
  零值 = 无上界),TS 插件 `ctx.provide` 按 `provideVersions` 主版本注册;
  Go 插件须自己 `WithVersion(主版本)` 与声明一致。装配期
  (`Up`/`UpLazy`/`Deferred.Ensure`/热重载)核对实际注册主版本与声明:
  对不上明示报错并回滚,不让消费者拿到「自以为 v2 实为 v1」。
  精确 semver(含次/补丁与 `!=` 排除类)只在 plan 判定;内核投影是地板/天花板,
  不是等价翻译。
- **三个版本互不相干**:插件 `version` 是发布版本;服务版本是单个服务契约的
  版本(接口不兼容变更升主版本);`contract.APIVersion` 是内核契约面
  (contract 包接口/值类型)的大版本,破坏性变更才升。服务升到 2.0.0 不动
  `APIVersion`;`APIVersion` 升版也不要求服务改版本。`engines.ada` 约束的是
  宿主版本,是第四个,同样独立。
- **边界**:热重载换版时只核对新版声明与注册一致,不重跑全图 plan——
  消费者约束对新提供版本的兼容性靠内核 Min/MaxVersion 门控兜底
  (必需消费者会 pending 而非拿到不兼容版本),plan 级诊断要等下次全量装配。

## 8. 验证命令

```powershell
go test -race -count=1 ./version ./plugin ./bundle
go test -race -count=1 ./...
pwsh scripts/guard.ps1
```