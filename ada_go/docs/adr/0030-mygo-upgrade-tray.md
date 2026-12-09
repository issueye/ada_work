# ADR 0030:mygo 0.10.0 → 0.11.1(为托盘)—— **暂缓**

- 状态:**已暂缓**(2026-12-09);不实施,保留为技术证据
- 复议日期:2027-03-31(或 `mygo` 修复交互回归后立即复议)
- 相关:AGENTS §5.2/§5.3/§12、[ADR 0019](0019-ui-plugin-integration.md)、[plugin-authoring.md](../plugin-authoring.md)

## 1. 为什么写这份 ADR(而不是删掉草稿)

托盘功能已决定**搁置**,但这次升级做过实测,结论是硬的:

- 升级**能编译**,导出面兼容;
- 但带来一个**可复现的交互回归**,而且三条绕过路径都失败了。

把这三点记下来,下次有人想"顺手升个 mygo 版本"时不必重跑一遍;
也给上游提 issue 时留下最小复现。

## 2. 需求背景

桌面宿主 `ada_chat` 缺「托盘图标 + 右键菜单」:窗口关掉或被遮挡后,
用户没有常驻入口看机器人状态、快速建会话、退出应用。

`mygo` 是唯一 UI 依赖,托盘能力要它提供:

| 版本 | 有没有 Tray | 大小 |
|---|---|---|
| **v0.10.0**(现用) | **没有**(无 `tray*.go`) | 165 文件 / 36,879 行 |
| v0.11.1 | `NewTray` / `SetMenu` / `PopUpMenu` / `OnClick` / `OnRightClick` / `SetIcon` / `SetTitle` / `SetToolTip` / `Destroy` | 207 文件 / 44,553 行 |

参考实现:同作者的 `bowel`(`tray.go`)。

## 3. 实测结论

### 3.1 编译:通过

`go mod edit -require=github.com/egoist/mygo@v0.11.1 && go mod tidy`,
`ada_chat` 的 `go build ./...` 通过,无编译期破坏。

### 3.2 回归:两个 UI 测试失败

```
v0.10.0   TestBotPermissionPicker PASS   TestBotThinkingPicker PASS   ← 基线
v0.11.1   TestBotPermissionPicker FAIL   TestBotThinkingPicker FAIL
```

症状:**「编辑机器人」对话框里的下拉第一次点击无效,要点两次**。

逐帧扫描确认下拉**从未在任何一帧出现**,不是动画时序问题:

```
firstClick  err=<nil> found=false    ← 没打开
secondClick err=<nil> found=true     ← 才打开
```

### 3.3 三条绕过路径都失败

| 尝试 | 结果 |
|---|---|
| 保留 `field.Select`(lobe-mygo) | 失败 |
| 升 lobe-mygo 到新版(它给下拉加了 `ui.Scroll`) | 失败,同症状 |
| **自绘下拉**(照抄本仓 `botModelPicker` 的成熟范式) | **也失败** |

第三条最有信息量:**同一个自绘下拉在「新建机器人」模式一次点击就开,
在「编辑机器人」模式不开**。所以根因不在下拉实现,而在 v0.11.1 里
与「连续打开两次 Modal」相关的某层语义(命中测试 / 元素身份 / `mui.Local`
生命周期),还没定位到具体位置。

期间也确认过:菜单遮罩无残留、Modal 源码未变(两个版本都是 91 行)、
`mui.Local` 用法与仓内既有代码一致。

## 4. 决策

**暂缓托盘,不升级 mygo。** 工作树回到 v0.10.0 基线,两个测试恢复通过。

理由:AGENTS §0 红线 6 要求「能力先存在」,但同一条红线也要求
「不预估威胁、不拿『以后再说』挡住能力」——这里的情况不同:
**能力(托盘)不是被安全理由挡住的,是被一个未定位的上游回归挡住的**,
而绕不过去就不该硬塞进产品。用两次点击换取托盘,是体验债不是取舍。

## 5. 替代方案(保留待评)

| 方案 | 做法 | 评价 |
|---|---|---|
| **A. 等 mygo 修回归后再升** | 复议时重跑本 ADR §3 的三个测试 | 首选。回归修好后成本最低 |
| **B. 二分定位后绕过** | 在 v0.11.1 上做最小复现,定位到具体层再决定 | 值得做,但要限时;定位不到就转 C |
| **C. 自建平台级托盘** | Windows `Shell_NotifyIcon`、macOS `NSStatusItem`、Linux StatusNotifierItem | 不动 UI 框架、无回归风险;代价是三平台各一套原生实现 |
| D. 接受两次点击 | 只升版本 | **否决**:把已知回归带进产品 |

## 6. 复议条件

任一条成立即重新评估:

1. `mygo` 修复「编辑对话框内下拉首击无效」的回归——复议时跑本 ADR §3.2 的两条测试即可判定;
2. 托盘成为明确的产品阻塞(有具体用户诉求与验收口径),此时直接走方案 C;
3. `mygo` 再发 0.12+,届时需**重新实测**而非沿用本文结论。

## 7. 复议时的检查清单

```powershell
cd ada_chat
go mod edit -require=github.com/egoist/mygo@v0.11.1
go mod tidy
go build ./...
go test ./internal/ui -run 'TestBotPermissionPicker|TestBotThinkingPicker' -count=1
# 都 PASS 才可以继续评估托盘;任一 FAIL 则维持暂缓
git checkout -- go.mod go.sum
```
