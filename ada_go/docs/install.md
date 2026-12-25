# M5 安装与签名(install)

> 配套 [plugin-kernel-design.md](plugin-kernel-design.md) §13.4(签名与安装)、§13.2(信任等级)。

## 1. 范围

```
platform/install/     L2 基础设施:清单校验、Artifact 摘要、Ed25519 验签、原子安装、本机索引(index.json)、assets 下载缓存引擎
platform/host/cli     verify / install / list 命令
```

本刀已包含**校验、原子安装、本机索引、卸载/升级/回滚、离线/在线仓库、CLI 安装同意、assets 大文件下载缓存引擎(批 D)**;
不包含桌面确认框、官方 keyring 与分布式安装锁(见 §6)。

## 2. 签名格式

签名覆盖组合摘要:后端 Artifact、UI 产物、附加文件、assets 声明四分量统一绑定
(`ada_plugin.PayloadDigestWithAssets(backendDigest, uiDigest, extrasDigest, assetsDigest)`,缺失分量为 `""`):

```
组合摘要 = sha256("ada-plugin-payload-v2\n" + backendDigest + "\n" + uiDigest + "\n" + extrasDigest [+ "\n" + assetsDigest])
```

**assets 声明**(大文件资产):清单 `assets[]` 每项 `{name,url,sha256,size,path}`——
本体不进插件包,安装后按声明下载到插件目录内 `path`。校验(agent/ui 两侧同口径):
`name` 非空唯一(≤64 项);`url` 必须 https(拒 http/file、带凭据/fragment);
`sha256` 为 64 位小写 hex;`size` 在 1..2GiB;`path` 为规范相对路径
(拒绝对路径/`..`/反斜杠/非规范写法),彼此不重复(大小写折叠与父子撞名一并拒),
不落在 `plugin.json`/`plugin.sig.json`/`ui.manifest.json` 保留名上。
落点与包内已有文件重名在 `VerifyDir` 查:已有文件只接受大小与哈希都与声明一致
(已下载本体,已装目录重验),否则拒绝覆盖。`assetsDigest` 按 `name` 排序逐项喂五字段,
改任一字段(URL/哈希/大小/路径/名称)组合摘要必变、验签失败;**无 assets 时
组合摘要与三分量时代逐字一致**,旧签名/索引/仓库摘要不失效。资产本体不进
附加文件摘要(由声明分量绑定),下载前后组合摘要不变。
原文 = "ada-plugin-v2\n" + <plugin.json 原文> + "\n" + <组合摘要>
签名 = ed25519(privateKey, 原文)
```

**附加文件** = 插件目录递归下全部普通文件,减去已被其它分量覆盖的:
根 `plugin.json`(签名原文逐字节覆盖)、根 `plugin.sig.json`(签名本身,计入会自引用)、
TS 源码(进 backendDigest)、UI 产物清单与文件表(进 uiDigest)。
其余一律算附加:数据/模型/`skills/`/`config.schema.json`/`package.json`/artifact 文件/
README/隐藏文件/`node_modules/`、UI 目录里清单外的文件,等等。
`extrasDigest` 按相对路径(正斜杠归一)字节序排序,每项喂「路径\0字节数\0内容 sha256」;
无附加文件时为 `""`。空目录不进摘要(安装复制也不落盘空目录)。
符号链接、非普通文件、路径含反斜杠、大小写折叠后重名一律拒绝;
附加文件数/总字节超上限(默认 1000 / 16 MiB,`Options.MaxFiles/MaxBytes` 可调)拒绝——
大文件走 assets 下载机制,不塞进插件包。

`plugin.sig.json`:

```json
{ "keyId": "official-2026", "algo": "ed25519", "signature": "<base64>", "digest": "sha256:…" }
```

- 只接受 `ed25519`(缺省 algo 视为 ed25519;其它算法拒绝)。
- 密钥来自调用方提供的 key ring(`keyId → {public, trust}`);未知 keyId → 拒绝。
- **篡改清单、后端、UI 产物或任一附加文件都会验签失败**(组合摘要与清单原文都在原文里)。
- `digest` 必填:桌面端不重算后端摘要,只能用签名里的组合摘要验签
  (纯 UI 插件桌面端可独立重算 UI + 附加文件分量并核对)。
- **旧算法已废弃,不兼容**:旧签名(摘要等于后端 Artifact 摘要、或缺 `digest`)与
  旧索引/仓库摘要一律不符,报错明示「需重新安装(重新签名发布)」;已安装插件需重新安装。

## 3. 信任等级

| 情况 | 信任 |
|---|---|
| ts / ui + 有效签名 | 密钥声明的 trust(`verified` / `official`;`builtin` 应只出现在随二进制编译的插件) |
| ts / ui + 未签名(未要求签名) | `third-party` |
| ts / ui + 未签名(要求签名) | 拒绝 |
| go 插件 | `builtin`(Go 代码编译进宿主,没有 Artifact 可签) |

- Go 插件目录里出现 `plugin.sig.json` → 拒绝(签名只针对 Artifact)。
- `trust` 值来自密钥文件,不来自清单自述。

## 4. 安装语义

`install.Install(src, destRoot, opts)`:

1. `VerifyDir`:清单 → Artifact 摘要 → UI 产物(`ui.manifest.json` + 文件表) → 附加文件摘要 → 组合摘要 → 验签;
2. 在 `destRoot` 下建临时目录`.install-*`;
3. 复制目录:拒绝符号链接,限制文件数(默认 1000)与总字节(默认 16 MiB);
4. `rename` 到 `<destRoot>/<id>@<version>/`;
5. 目标已存在 → 拒绝覆盖(更新必须走新版本目录);
6. 任一步失败 → 删除临时目录,既有目录不受影响。

### 4.1 assets 下载缓存引擎(`AssetStore`,批 D2/D3)

声明(§2)与本体分离:插件包只带 `assets[]` 声明,本体由
`install.AssetStore` 按声明下载。引擎只懂「按哈希取文件」,不懂插件语义:

- **内容寻址缓存**:`Dir/<sha256 前2位>/<sha256>`,同一哈希跨插件、跨版本
  只存一份;`Ensure(ctx, asset, progress)` 保证本体在缓存内并返回路径,
  命中只查大小(`VerifyOnHit` 打开时全量验哈希,宿主按缓存可信度选)。
- **流式下载 + 断点续传**:下到同目录 `.part`,已有断点带 `Range` 续传
  (服务端不支持/状态对不上则清掉重下,封顶防死循环);大小与 sha256
  校验通过才原子改名进缓存,哈希不符删 `.part` 明示
  `ErrAssetHashMismatch` 不自动重试。网络错误/5xx/429 退避重试
  (`Retries`/`RetryBase`/`Timeout` 可调,尊重 `Retry-After`),4xx 不重试;
  取消保留 `.part` 下次续。并发同哈希单飞,进度回调已节流
  (100ms/256KiB,终态必回调,含续传前缀与速率)。
- **落盘**:`Materialize(ctx, assets, destDir, progress)` 逐项 Ensure 后
  硬链接(跨卷复制)到 `destDir/<path>`,不复制大文件;落点先全量校验
  (越界/保留名/重复/符号链接逃逸拒绝),落盘期间钉住哈希防淘汰。
  中途失败已落盘项保留,调用方应在临时目录装配后整体改名。
- **配额淘汰**:`Quota>0` 时 Ensure 后按 LRU(访问时间)淘汰超额缓存
  条目;在途 `.part`、刚 Ensure 的与钉住的不淘汰(软上限);已硬链接
  落盘的文件不受淘汰影响。插件 zip 下载(`FetchArtifact`)共用同一
  流式引擎,只是不带哈希/续传(16MiB 上限、整包读入)。
- **旧文件认领**:`Adopt(asset, src)` 把已在盘上的文件按大小+哈希校验
  后硬链接进缓存(源保留),给旧版私有下载目录迁移用,免重下;
  不存在/不符返回 `(false, nil)`,调用方照常 Ensure 下载兜底。

**宿主内置声明**:assets 声明不必只来自插件清单——宿主自有大文件可
在宿主代码里声明同一 `ada_plugin.Asset` 结构复用引擎。现例:桌面
语义索引模型 potion-code-16M-v2 四文件声明在
`ada_chat/internal/app/index_model.go`(URL/大小/SHA256 锁定),设置
开关默认关、显式开启才下载(开关即同意,与插件安装同意/启停三态
分离),缓存 `<数据目录>/assets-cache/`(配额 2GiB、`VerifyOnHit`),
硬链接落 `<数据目录>/models/potion-code-16M-v2/` 传 ada_index;
旧版私有下载文件启动时经 `Adopt` 认领,损坏的只重下该文件。

## 5. CLI

```powershell
go run ./cmd/ada verify plugins/tool/git-helper
# 插件: git-helper@0.1.0(ts)
# 摘要: sha256:...
# 信任: third-party
# 已签名: false

go run ./cmd/ada verify <目录> -keys keys.json -require-signature
go run ./cmd/ada install <目录> -dest <安装根> -keys keys.json -require-signature -yes
go run ./cmd/ada list -dest <安装根>
go run ./cmd/ada uninstall un-demo -dest <安装根>
go run ./cmd/ada upgrade <新版本目录> -dest <安装根> [-yes] [-keep]
go run ./cmd/ada rollback <插件 id> -dest <安装根>
go run ./cmd/ada update <插件 id> -repo <仓库目录> |-repo-url <索引 URL> -dest <安装根> [-yes]
go run ./cmd/ada repo <仓库索引 URL> [-keys 密钥文件] [-require-repo-signature]
```

`keys.json` 格式:

```json
{ "official-2026": { "public": "<base64>", "trust": "official" } }
```

退出码:0 成功 / 1 校验或安装失败 / 2 用法错误(含未确认安装)。install 家族每条命令的签名/示例/判读全参考见 [plugin-api-reference.md](plugin-api-reference.md) §1.4,本文只记安装语义与边界。
`uninstall` 删除该 id 的**全部版本**并清理索引;只有索引登记、且位于安装根之下的目录才会被删除。
`upgrade` 校验新版本 semver **高于**已装版本 → 安装新版本 → 删除旧版本目录,索引收敛为单条最新记录;拒绝降级与同版本重复。
`-keep` 保留旧版本作为回滚点;`rollback` 删除当前最新版本并把索引回退到次新版本(需要先 `-keep` 升级过)。
`repo` 通过 HTTP 读取**在线仓库索引**(`repo.json`,上限 1 MiB/20s),可选验签同目录 `repo.sig.json`;只读索引,**不下载插件**。
`-repo-url` 让 `update` 走**在线仓库**:索引条目可带 `source`(artifact zip URL),下载→安全解包(拒绝路径逃逸/符号链接,16 MiB/1000 文件上限)→校验摘要→`Upgrade`。`repo.json` 可用 `repo.sig.json` 签名(Ed25519,消息 `ada-repo-v2\n<索引原文>`);`-require-repo-signature` 要求仓库必须带签名。`repo.json` 列出 `{id,version,dir,digest}`,按 semver 选最高版本、校验摘要后复用 `Upgrade`;已是最新/降级/摘要不匹配/目录逃逸都拒绝。
`-yes` 是**安装同意**:插件声明了任一权限(`caps` / `host` 宿主命名空间 / `hostMethods` / `ui.capabilities` 界面能力 / `assets` 资产下载)时,没有 `-yes` 会先逐类展示全部权限并拒绝安装(退出码 2);无 `caps` 但有 `host:["shell"]` 或 `assets` 同样拦截,五类全空才免同意。`assets` 逐项展示名称、大小(字节)与来源域名。`verify` 同样逐类展示五类权限。

## 6. 偏差与边界

1. **本机索引/卸载/升级/回滚/离线/在线更新 + 安装锁已实现**:同一 `destRoot` 上的 platform/install/uninstall/upgrade/rollback 由 `.install.lock` 串行化(锁被占用即失败);锁超过 `InstallLockTTL`(10 分钟)视为崩溃残留并回收。artifact 不单独签名,靠索引签名+digest。
2. **安装同意只有 CLI 级**:`-yes` 让 `ada install` 在展示全部权限(caps/host/hostMethods/ui.capabilities/assets)后继续;桌面确认框/逐项授权未实现,`-yes` 是一次性整体同意。
3. **没有 `$ADA_HOME/keys` 与官方 keyring**:key ring 由调用方显式提供。
4. **安装 trust 已进入 caps 授权表**:`install.LoadDir` 按 `index.json` 选出每个 id 的最新版本,
   并用索引 trust 覆盖清单自述;CLI/server 识别安装根目录后交给
   `builtins.ApplyAutoGrants` 灌进 Broker。直接绕开安装根、从普通磁盘目录加载仍按
   `third-party` 处理。
5. **摘要覆盖全部文件内容**(后端/UI/附加,见 §2);目录级元数据(权限、空目录)不参与签名。`ui.manifest.json` 只以规范化字段进 uiDigest,未知字段与格式不进(解析端同样忽略未知字段);`plugin.json` 由签名原文覆盖,未签名时不进组合摘要。
6. **安装锁是进程级文件锁**:`.install.lock` + `InstallLockTTL` 能挡住同一 `destRoot` 的并发安装,但不是分布式锁;TTL 误回收仍可能。
7. **Windows 长路径/保留名**未处理:安装路径长度与保留名未显式校验。

## 7. 测试矩阵

| 场景 | 用例 |
|---|---|
| 合法签名 → verified,摘要一致 | `install.TestSignedVerified` |
| 清单篡改 → 验签失败 | `install.TestTamperedManifest` |
| 错误密钥 / 未知 keyId | `install.TestUnknownKeyAndBadSignature` |
| 未签名 third-party;要求签名则拒绝 | `install.TestUnsigned` |
| Go 插件 builtin,不接受 Artifact 签名 | `install.TestGoPluginBuiltin` |
| 原子安装、拒绝覆盖 | `install.TestInstallAtomic` |
| 符号链接拒绝 | `install.TestRejectsSymlink`(平台不支持时跳过) |
| 文件数/总大小上限 | `install.TestInstallLimits` |
| CLI:verify 能力清单、install 同意(-yes) | `platform/host/cli.TestVerifyCaps`、`platform/host/cli.TestInstallConsent` |
| 索引写入与 List / 空索引 / 索引损坏 | `install.TestIndexWrittenAndListed`、`TestListEmpty`、`TestListCorrupt` |
| CLI list:安装后条目、空列表 | `platform/host/cli.TestList`、`platform/host/cli.TestListEmpty` |
| 卸载:删除全部版本 + 清理索引 / 未知 id / 索引越界拒绝 | `install.TestUninstall`、`TestUninstallUnknown`、`TestUninstallRejectsOutside` |
| CLI uninstall:卸载后列表为空 / 未知 id | `platform/host/cli.TestUninstall`、`platform/host/cli.TestUninstallUnknown` |
| 升级:清理旧版本 + 索引只剩最新 | `install.TestUpgrade` |
| 升级拒绝:未安装/同版本/降级 | `install.TestUpgradeRejects` |
| CLI upgrade:旧目录清理 + list 最新 | `platform/host/cli.TestUpgrade` |
| KeepPrevious 保留旧版本 / Rollback 回退 / 单版本拒绝 | `install.TestUpgradeKeepPrevious`、`TestRollback`、`TestRollbackNoPrevious` |
| CLI upgrade -keep + rollback / 单版本回滚失败 | `platform/host/cli.TestRollback`、`platform/host/cli.TestRollbackNoPrevious` |
| 仓库 Latest 选版 | `install.TestRepoLatest` |
| UpdateFromRepo 更新并清理旧版 | `install.TestUpdateFromRepo` |
| 已是最新/摘要不匹配/目录逃逸 | `install.TestUpdateFromRepoRejects` |
| CLI update 成功/已是最新 | `platform/host/cli.TestUpdateFromRepo` |
| 仓库签名:往返/缺签名/篡改/固定 keyring | `install.TestRepoSignature`、`TestUpdateFromSignedRepo` |
| CLI update -require-repo-signature 缺签名拒绝 | `platform/host/cli.TestUpdateRequiresRepoSignature` |
| 在线索引:未签名可读/require 缺签名拒绝 | `install.TestFetchRepoIndex` |
| 在线索引验签:通过/篡改拒绝 | `install.TestFetchRepoIndexSigned` |
| CLI repo:读取/require 缺签名 | `platform/host/cli.TestRepo` |
| 下载+解包+校验 | `install.TestFetchArtifactExtract` |
| zip slip/非法 scheme 拒绝 | `install.TestArtifactRejects` |
| 在线更新(索引→artifact→Upgrade) | `install.TestUpdateFromRemote` |
| CLI update -repo-url 在线更新 | `platform/host/cli.TestUpdateRemote` |
| 安装锁:占用拒绝/结束后清理 | `install.TestInstallLock` |
| 过期锁回收 | `install.TestInstallLockStale` |
| 安装根按索引 trust 加载 | `install.TestLoadDirUsesInstallTrust` |
| UI 插件:未签名/签名/篡改/缺产物 | `install.TestVerifyUIUnsigned`、`TestVerifyUISignature`、`TestVerifyUIRejectsTamper`、`TestVerifyUIRejectsSourceOnly` |
| 全栈插件组合摘要 + ui/ 不进后端源码 | `install.TestVerifyFullStackCombinedDigest`、`loader.TestCollectSourcesSkipsUI` |
| 附加文件签名覆盖/篡改检出/排序确定 | `install.TestSignedExtrasTamperDetected`、`TestExtrasDigestInInfo`、`ada_plugin.TestExtrasDigest*` |
| 旧算法签名拒绝(明示重新安装) | `install.TestOldSignatureRejected` |
| ui/ 清单外文件进摘要、附加超限拒绝 | `install.TestUIStrayFileAndOversizeExtra` |
| assets 非法声明逐项拒绝(http/坏哈希/超限/逃逸/重名/保留名,两侧) | `ada_plugin.TestAssetsRejected` |
| assets 摘要随声明变化、重排不变、无声明摘要不变 | `ada_plugin.TestAssetsDigestBindsDeclaration`、`TestPayloadDigestWithAssets` |
| assets 声明签名绑定、篡改 URL 验签失败 | `install.TestSignedAssetsDeclarationBound` |
| assets 落点已有文件:一致接受/不一致拒绝覆盖、下载前后摘要不变 | `install.TestAssetsPathExistingFile` |
| consent 展示资产名称/大小/来源域名 | `install/cli.TestConsentCoversAllPermissions`(只有 assets) |
| assets 引擎:下载/命中/续传/哈希不符/重试/配额/落盘 | `install.TestAsset*`(Ensure/Resume/HashMismatch/RetryPolicy/QuotaEviction/Materialize 等) |
| assets 旧文件认领:对上进缓存零请求、不符走下载 | `install.TestAssetAdopt`、`ada_chat/internal/app.TestIndexModelLegacyAdopt` |
| 宿主内置声明:模型下载/续传/开关口径 | `ada_chat/internal/app.TestIndexModel*`、`TestSemanticIndexModelSwitch` |

## 8. 下一步

1. `$ADA_HOME/keys` 与 keyring;签名发布工具(生成 `plugin.sig.json`)。
2. 分布式安装锁与 Windows 长路径。
3. 桌面确认框/逐项授权(替代 CLI 的 `-yes` 整体同意)。
4. 安装根目录的 `plan`/`inspect` 展示 trust 来源与 caps 自检。

## 9. 验证命令

```powershell
go test -race -count=1 ./install
go run ./cmd/ada verify plugins/tool/git-helper
go test -race -count=1 ./...
pwsh scripts/guard.ps1
```
