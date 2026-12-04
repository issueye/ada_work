# Mermaid 图表

聊天里写 ` ```mermaid ` 围栏,收尾后会被画成图:排版用 [limu](https://github.com/firede/limu),
绘制用 `limumygo`,在 MyGo 的窗口里原生画线、填充和文字——不走 SVG、不嵌浏览器。

```mermaid
flowchart LR
  A[模型输出] --> B{围栏闭合?}
  B -- 是 --> C[limu 排版]
  C --> D[limumygo 绘制]
  B -- 否 --> E[仍按代码块显示]
```

## 行为

- **切分**:正文与工具结果按「已闭合的 ` ```mermaid ` 围栏」切段,其余部分仍交给原来的
  markdown 渲染;一段正文里可以有多张图。
- **流式期间不切**:`Animated` 的段落照旧交给 markdown(图以代码块出现),这一轮收尾后
  再换成图,避免把正在流入的段落拆成多块导致打字动画重播。
- **主题**:`c.Theme().Dark` 决定用 `style.Kohu()` 还是 `style.KohuDark()`;切换主题只重绘,
  不重新排版。
- **宽度**:把容器的上一帧宽度作为 `MaxWidth` 交给 limu,图会自己换行收窄;第一帧还没有
  尺寸时用 640 兜底。不做缩放(会让描边发糊),也不套横向滚动容器——它会限制高度,
  把图纵向裁掉。
- **失败回退**:`limu.Layout` 报错时显示 mermaid 代码块 + 一行「图表无法解析: …」,
  不影响同一段正文的其它内容。
- **缓存**:排版结果按源码 SHA-256 缓存(最多 64 条,满后整体丢弃),错误也缓存;
  聊天每帧重建视图,不能每帧跑 `limu.Layout`。
- 图里的链接不会自动打开(宿主没有接 `Widget.Clicked`);悬停仍显示 limu 的 tooltip。

## 为什么不用别的做法

- **不 fork `lobe-mygo` 的 markdown**:它没有暴露 code block 渲染钩子;为一张图维护一个
  上游包的 fork 不划算。聊天里的 mermaid 是顶层块,按围栏切分足够。
- **不渲染 SVG**:MyGo 没有 SVG 光栅化;`limu/svg` 的产物还得再转一次,而 `limumygo`
  直接画在窗口里,字体与主题都是应用自己的。

## 依赖

`go.mod` 新增 `github.com/firede/limu` 与 `github.com/firede/limu/limumygo`(间接
`golang.org/x/image`、`golang.org/x/net` 升级)。limumygo 要求 MyGo ≥ `v0.7.4`,
本仓库用 `v0.10.0`。

## 验证

```powershell
go test ./internal/ui -run 'TestSplitMermaid|TestLayoutMermaid|TestMermaid' -v
```

- `TestSplitMermaid`:闭合/未闭合围栏、多图、大小写与前导空格、纯正文;
- `TestLayoutMermaid`:排版成功、缓存命中、坏图报错且错误被缓存;
- `TestMermaidRendersInFrame`:无头渲染一帧,和「同样内容的代码块」比像素差异,证明图真的画出来了;
- `TestMermaidInvalidFallsBack`:坏图不 panic,回退成代码块。
