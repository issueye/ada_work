# 工具调用卡片展示评审与整改（2026-12-22）

> 范围：对话消息里的工具调用卡片（`ada_chat/internal/ui/tools.go` 的 `toolCard`）——
> 折叠标题、展开后的「参数」与「结果」。用户提供的截图暴露了 4 个排版问题：
> 代码修改的原始 JSON 参数像转义日志、UTF-8 BOM 出现在正文首行、CRLF/LF 处理不一致、结果排版过密。

## 1. 问题与判断

1. **修改代码时卡片展示得像调试转储。** `write_file` / `edit_file` 的 `content`/`old`/`new`
   被塞进 `json` 高亮器后，整段代码变成带 `\n`、`\"` 的单色转义串；用户需要自己在脑中还原
   修改前后的行。展开卡片里没有 diff 语义、没有增删计数。「修改了什么」是第一任务，
   原始参数不是。
2. **UTF-8 BOM（EF BB BF）没有被展示层消化。** BOM 是零宽不可见字符：出现在内容开头时
   它会劫持首行，甚至在 `json.Unmarshal` 直接报非法字符，连带让标题里的路径/命令消失。
   需要明确提示，但不能把不可见字符当正文渲染。
3. **CRLF 与 LF 没有抹平。** Windows 工具结果/文件常带 `\r\n`，Unix 侧是 `\n`；
   一行 LCS diff 若直接按原始字节比较，会把只改换行符的整段内容显示成「全删全加」，
   代码块排版也混入多余回车。比较与展示都应在 LF 下进行。
4. **结果输出被 Markdown 压成一整段。** `markdownView` 适合报告，但 shell 输出/代码里的
   单换行会被 Markdown 视作空格，几行长代码并成一大段；JSON 也没有语言高亮。需要按形态
   分流：统一 diff → 红绿 diff；普通多行 → 等宽代码块；真正的报告才走 Markdown。

## 2. 已落地整改

### 2.1 `edit_file` / `write_file` 用 diff 展示

- 新增 `ada_chat/internal/ui/tool_diff.go`：`toolChangeFor(call)` 解析 `write_file` /
  `edit_file` 的 `path` 与内容；`toolLineDiff` 做按行 LCS（公共前后缀先裁，DP 预算 200k，
  超限回退全删全加），输出带旧/新行号的上下文行。`collapseDiffHunks` 只保留变更前后 2 行
  并插入「… 已省略 N 行未改动」。最多显示 160 行，超出时尾部标省略数量。
- `edit_file`：删除行 `−` 用 `ErrorBg`/`Error`，新增行 `+` 用 `SuccessBg`/`SuccessText`，
  同一处改动先删后加（unified diff 的阅读顺序）；`all=true` 标「全部替换」。
- `write_file`：把文件 `content` 按新增行展示，标题行显示 `+N 行`；空文件显示「空文件」。
- 折叠标题行右侧追加 `+N −M` 的轻量统计，扫过程区时不用展开也能看到改动规模。
- `run_shell` 等任意工具返回 `diff --git` / `@@` / `---` / `+++` 时也识别成同一套
  红绿 diff 布局（`toolResultLooksLikeDiff` 必须同时见 diff 头与 +/- 行，避免误判普通输出）。
- 原始参数不再默认铺开；`toolChangeView` 用「变更 / 文件内容 + path + 统计」+ diff 替代。
  拿不到 `old`/`new`/`content` 或参数不是合法 JSON 时仍回退原来的原始参数卡，不丢信息。
- 局限：`write_file` 的 Args 只有新内容，宿主无旧文件字节，不能伪造删行；需要真 before/after
  由 `run_shell git diff` 或未来宿主补充文件内容。diff 行只有增删语义色与等宽，不逐 token
  语法着色（避免大量 DOM 行做过重的 highlight 计算）。

### 2.2 BOM（EF BB BF）

- `normalizeToolText`（只作用于展示）只在开头检测并剥离 `\uFEFF`，同时返回是否检测到 BOM；
  原 Args/Result/会话记录不改。
- `parseToolArgs` 先剥 BOM 再 `json.Unmarshal`：带 BOM 的参数也能取到标题主参数（path/command）。
- 卡片在 BOM 内容或编辑内容前显示小字：「含 UTF-8 BOM（EF BB BF）· 仅预览已去除，不改变实际内容。」
- 编辑/写入 diff 使用剥离后的内容，首行不再出现零宽字符。

### 2.3 CRLF / LF

- 展示统一流程：`\r\n` → `\n`、独立 `\r` → `\n`，覆盖 diff 比较、上下文行、代码块与
  失败结果文本。`prettyToolArgs` 也只做缩进+换行清洗，不改 JSON 内的转义内容。
- `edit_file` 若 `old` → `new` 去掉换行差后完全相同（`oldRaw != newRaw` 但归一化相等），
  不生成整篇假 diff，改为提示「仅 CRLF / LF 换行差异；预览已统一为 LF，文本内容没有变化。」

### 2.4 结果输出排版

- `toolResultView` 按内容形态分流：
  - 统一 diff → `toolDiffView`（红绿逐行、等宽、可折行）；
  - 含换行且不是 Markdown 报告 → `code.Highlighter`（等宽、保留换行、`Wrap:true`，
    合法 JSON 自动用 `json` 语言）；
  - 短文本或真 Markdown（标题、≥2 条列表/有序列表、≥2 行表格、代码围栏、引用）→ 原
    `markdownView`，不牺牲报告样式。
- 失败结果保留红底危险样式，但文本也先做 `normalizeToolText` 再展示。
- 普通工具参数 `prettyToolArgs` 展成缩进 JSON 再高亮，不再是压缩的一行转义串。

## 3. 验证与截图

```powershell
cd ada_chat
go test ./internal/ui -run 'Test(NormalizeToolText|ParseToolArgs|ToolChangeFor|ToolResultDiffDetection|ToolCardEdit|ToolCardWrite|ToolCardResult|ToolCardUnified)' -count=1
go test ./internal/ui -count=1
```

- `tool_diff_internal_test.go`（纯函数回归）：BOM 检测/剥离、CRLF+CR 统一、BOM 参数解析、
  edit 上下文与先删后加顺序、仅换行差异、write_file BOM、超大 diff 截断、diff 识别与
  Markdown 启发式。
- `tool_card_review_test.go`（无头 UI 真实渲染）：编辑卡片不出现原始 `"old"` JSON，显示
  diff 行与 `+1 −1`；写入卡片出现 BOM 提示与三条 `+` 行；多行代码结果逐行保留、不再被
  Markdown 合并成一句；统一 diff 结果走 diff 布局。原 `TestToolRow*` /
  `TestToolCardScrollsInternally` / `TestTurnDoneCollapsesDetails` 均通过。
- 截图：
  - [edit_file diff](../ui-review-2026-12-22/images/tool-card-edit-diff.png)
  - [write_file BOM](../ui-review-2026-12-22/images/tool-card-write-bom.png)
  - [多行代码结果](../ui-review-2026-12-22/images/tool-card-result-code.png)
  - [统一 diff 结果](../ui-review-2026-12-22/images/tool-card-result-diff.png)

## 4. 后续可做（未在本轮）

- 从宿主侧读取目标文件原内容，为 `write_file` 提供真正的 before/after diff（包括删行）。
- diff 行的语法高亮（目前仅有增删底色与等宽）、可点击 hunk 折叠、复制 patch；大结果时
  首屏只显示前 N 行并给「查看全部」。
- 把 `toolResultPrefersMarkdown` 的启发式补齐全角符号/HTML 片段；目前识别常见结构即可。
