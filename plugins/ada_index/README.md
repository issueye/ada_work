# ada_index

项目索引 sidecar：BM25 + Model2Vec 静态向量混合检索（RRF 融合），
base+delta 双层实时增量。独立 Go 模块，纯 Go 无 CGO，stdin/stdout
走 `ada_chat/procplugin` 协议 v3，stderr 只写日志。

## 启动参数

宿主经 Args 传入：

```
ada_index --data-dir <索引缓存根> --model-dir <模型目录>
```

- `--data-dir`：索引缓存根，按 root 路径 hash 分子目录。缺省用
  临时目录，并在 `index.status` 的 `dataDir` 字段明示（重启不保留）。
- `--model-dir`：Model2Vec 模型目录（需含 `tokenizer.json` 与
  `model.safetensors`，如 potion-code-16M-v2，256 维）。缺省或
  目录/文件不存在 → `model=missing`；文件损坏 → `model=error`。
  两种情况都降级纯 BM25、不崩溃，`index.open/status/search` 均
  明示 `model` 状态，`index.status` 另带 `modelError` 说明。
- `--version`：打印版本退出。未知参数退出码 2。

hello 自报 `server: ada_index`、`version`（0.3.0）、`protocol: 3`、
`extensions: ["index"]`，方法清单见下。

## 方法（JSON 形状定死）

| 方法 | 参数 | 结果 |
| --- | --- | --- |
| `index.open` | `{root}` | `{root,generation,files,chunks,coverage,model,pending}` |
| `index.close` | `{root}` | `{closed,refs}` |
| `index.search` | `{root,query,limit,mode}` | `{hits:[{path,line,endLine,symbol,snippet,score}],generation,coverage,pending,model}` |
| `index.touch` | `{root,paths:[绝对路径]}` | `{updated,generation}` |
| `index.status` | `{root 可空}` | `{roots:[{root,generation,files,chunks,coverage,pending,model,refs,cacheBytes,cacheDir,updatedAt,building,buildDone,buildTotal}],model,dataDir,modelDir?,modelError?}` |
| `index.rebuild` | `{root}` | 同单个 `RootStatus`（清缓存后异步重建的当前状态） |

事件帧：`index.progress {root,done,total}`（建索引进度）、
`index.changed {root,generation,pending}`（索引内容变更）。

语义约定：

- `root` 只信宿主传入（宿主已校验权限），本进程只规范化绝对路径。
  多工作区引用计数：`open` +1、`close` -1，归零才真关闭；
  未打开的 root `close` 返回 `{closed:false,refs:0}` 不报错；
  `search`/`touch` 对未打开的 root 自动打开（引用计数不变），
  `status` 指定未打开的 root 返回空 `roots`。
- 建索引异步：`open` 立即返回，`pending>0`/`coverage<1` 表示
  未建完，进度走 `index.progress`，完成以 `pending=0` 为准。
  `coverage` 为已索引文件占已知应索引文件（已索引+待处理+读失败）
  的比例。检索在构建期可用，结果带 `generation/coverage/pending`
  明示快照完整度。
- `mode` 为 `hybrid|bm25|vector`，缺省 `hybrid`；`limit` 缺省 20、
  封顶 100，snippet 截断，单帧守 8MiB 上限。`score` 语义随 mode：
  bm25 为 BM25 原始分，vector 为余弦相似度，hybrid 为 RRF 融合分。
  `path` 为相对 root 的斜杠路径，`line/endLine` 1 起。
- `touch` 同步更新：宿主写文件后调用，返回后立即可搜；不存在的
  路径落墓碑，root 外路径与目录忽略，hash 未变不计数。
  `updated` 为内容真正变化的文件数。
- `status` 每 root 另带：`cacheBytes`/`cacheDir` 为该 root 缓存
  目录体积与绝对路径；`updatedAt` 为最近内容变更（或重建）时刻
  的 Unix 毫秒（0 表示从未变更，温启动以缓存文件 mtime 近似）；
  `building` 表示构建/重建进行中，`buildDone`/`buildTotal` 与
  `index.progress` 同口径（已索引 / 已索引+待处理+读失败）。
- `rebuild` 清该 root 缓存并全量重扫重建：root 须已打开且不在
  构建中，否则报错明示（不自动打开、不排队）；`refs` 保留；
  `generation` 只升不降。构建期检索可用（partial 快照带
  `coverage`/`pending` 明示），轮询暂停、构建后兜底。
- `close` 归零真关并压实落盘，之后可再 `open` 温启动；
  `search`/`touch` 自动打开的 refs=0 工作区 `close` 即真关。

## 引擎

- **BM25**：代码分词拆 camelCase/snake_case/字母数字边界并保留
  整标识符，中文单字+二元组；符号名与路径加权。
- **向量**：Model2Vec 纯 Go 实现（WordPiece + 查表平均池化，
  池化剔除 `[UNK]`，L2 归一化），唯一依赖 `golang.org/x/text`。
  模型指纹（词表+张量形状）存入缓存，换模型/模型消失时只
  重编码向量、不重读文件；模型不可用时 hybrid 退化纯 BM25，
  vector 模式返回空命中并明示 `model`。
- **切块**：Go 文件用 `go/parser` 取函数/类型声明边界（含 doc
  注释，超长声明再切窗口，package/import 前导单独一块，解析失败
  回退窗口）；其他文本 60 行窗口+10 行重叠，符号名正则启发式。
  块身份 = 路径+符号名+内容 hash，改名凭内容 hash 复用向量。
- **实时增量**：base 不可变基线 + delta 内存层（墓碑、delta 优先
  合并、generation 快照）；delta 超基线约 5% 或空闲 10s 后台压实。
  外部变更靠 stat 轮询 400ms + 150ms 防抖 + hash 确认（不用
  fsnotify）；查询时对 top 命中 stat/hash 验鲜，变了当场重编码
  或丢弃。并发上限信号量（检索 8 路、构建按 CPU 封顶 8 worker），
  尊重 ctx 取消（含 wire cancel 帧）。
- **缓存抗 Kill**：基线原子写（临时文件+fsync+rename），delta
  日志长度前缀帧追加+fsync，尾部半帧丢弃；重启温启动按
  stat/hash 只补差。缓存损坏降级全量重建并记日志。

## 排除与边界

- 目录整棵跳过：`.git`、`node_modules`、`vendor`、`dist`、
  `build`、`target`、`out`、`bin`、`obj`、`.next`、`.cache`、
  `__pycache__`、`coverage`、`.venv` 等构建产物目录。
- 文件跳过：>1MB、二进制扩展名、`.min.js/.min.css`、内容前
  8KB 含 NUL；符号链接不跟随。
- `.gitignore` 最小实现：根与嵌套目录，支持目录名、`* ? **`
  通配、锚定（`/` 前缀或含 `/`）、取反（`!`）、目录限定
  （`/` 后缀）。边界：不读 `.git/info/exclude` 与全局
  gitignore，不做已跟踪文件豁免，字符类转义只支持 `path.Match`
  语义。
- Go 文件中声明之间的游离注释（非 doc）不入索引；超长单行
  按字节上限截窗口。
- 轮询在构建期暂停，构建后首轮轮询兜底捕获构建期变更；
  大仓 stat 轮询每 400ms 全量走一遍目录树（只 stat 不读内容）。

## 测试

```
CGO_ENABLED=0 go test ./...
```

覆盖 BM25 命中/符号、向量融合、touch 立即可搜、外部改文件
轮询、删除墓碑、Kill 后温启动、模型缺失/损坏降级、多 root
引用计数、排除/.gitignore、改名复用向量、查询验鲜与 RPC 往返。
