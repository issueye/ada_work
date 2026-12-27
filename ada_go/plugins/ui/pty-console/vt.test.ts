// vt.test.ts 是 ui/vt.ts 的单元测试：仓库没有 TS 测试框架，这里用 Node 24
// 内置 test runner + 类型擦除直跑（离线、无依赖）：
//   node --test ada_go/plugins/ui/pty-console/vt.test.ts
// 覆盖颜色/光标/清屏/回车覆盖/备用屏/跨片转义/宽字符/搜索高亮等终端语义。

import { test } from 'node:test'
import assert from 'node:assert/strict'
import { VtTerminal, paletteColor, charWidth, estimateSize } from './ui/vt.ts'

function text(t: VtTerminal): string {
  return t.plainText()
}

test('纯文本与换行', () => {
  const t = new VtTerminal(40, 10)
  t.feed('hello\r\nworld\r\n')
  assert.equal(text(t), 'hello\nworld')
})

test('SGR 颜色/粗体/下划线进 run', () => {
  const t = new VtTerminal(40, 10)
  t.feed('\x1b[1;32mok\x1b[0m plain \x1b[4munder\x1b[24m')
  const lines = t.renderLines(50, '')
  const runs = lines[0].runs
  assert.equal(runs[0].text, 'ok')
  assert.equal(runs[0].bold, true)
  assert.equal(runs[0].fg, paletteColor(2))
  const under = runs.find((r) => r.text.includes('under'))
  assert.equal(under?.underline, true)
})

test('256 色与真彩色', () => {
  const t = new VtTerminal(40, 10)
  t.feed('\x1b[38;5;196mA\x1b[48;2;10;20;30mB\x1b[0m')
  const runs = t.renderLines(50, '')[0].runs
  assert.equal(runs[0].fg, paletteColor(196))
  assert.equal(runs[1].bg, '#0a141e')
})

test('回车覆盖做进度条原位刷新', () => {
  const t = new VtTerminal(40, 10)
  t.feed('building 10%\rbuilding 68%\r')
  assert.equal(text(t), 'building 68%')
})

test('光标定位与清行/清屏', () => {
  const t = new VtTerminal(40, 10)
  t.feed('line1\r\nline2\r\nline3')
  t.feed('\x1b[2;1H\x1b[2KX')
  assert.equal(text(t), 'line1\nX\nline3')
  t.feed('\x1b[2J\x1b[Hfresh')
  assert.equal(text(t), 'fresh')
})

test('CSI 跨片切断仍能续接', () => {
  const t = new VtTerminal(40, 10)
  t.feed('a\x1b[3')
  t.feed('1mred\x1b')
  t.feed('[0m!')
  const runs = t.renderLines(50, '')[0].runs
  assert.equal(runs.map((r) => r.text).join('').trimEnd(), 'ared!')
  assert.equal(runs[1].fg, paletteColor(1))
})

test('OSC 标题被收下且不进屏幕', () => {
  const t = new VtTerminal(40, 10)
  t.feed('\x1b]0;D:\\work\\ada_work\x07PS> ')
  assert.equal(t.title, 'D:\\work\\ada_work')
  assert.equal(text(t), 'PS>')
})

test('备用屏进出不打散主屏', () => {
  const t = new VtTerminal(40, 10)
  t.feed('shell output\r\n$ ')
  t.feed('\x1b[?1049h\x1b[Hfull screen app')
  assert.equal(t.inAltScreen, true)
  assert.equal(text(t), 'full screen app')
  t.feed('\x1b[?1049l')
  assert.equal(t.inAltScreen, false)
  assert.equal(text(t), 'shell output\n$')
})

test('滚动区域与插入/删除行', () => {
  const t = new VtTerminal(40, 5)
  t.feed('a\r\nb\r\nc\r\nd\r\ne')
  t.feed('\x1b[2;4r\x1b[2;1H\x1b[L')
  assert.equal(text(t), 'a\n\nb\nc\ne')
})

test('自动换行与 pending wrap', () => {
  const t = new VtTerminal(20, 5)
  t.feed('12345678901234567890X')
  assert.equal(text(t), '12345678901234567890\nX')
})

test('宽字符占两列且可被覆盖', () => {
  const t = new VtTerminal(40, 10)
  t.feed('中文ab\rX')
  assert.equal(text(t), 'X文ab')
  assert.equal(charWidth('中'.codePointAt(0) || 0), 2)
  assert.equal(charWidth('a'.codePointAt(0) || 0), 1)
})

test('DEC 线条字符集', () => {
  const t = new VtTerminal(40, 10)
  t.feed('\x1b(0lqk\x1b(B')
  assert.equal(text(t), '┌─┐')
})

test('resize 变矮把顶部行进回滚', () => {
  const t = new VtTerminal(40, 5)
  t.feed('1\r\n2\r\n3\r\n4\r\n5')
  t.resize(40, 3)
  assert.equal(text(t), '1\n2\n3\n4\n5')
  t.resize(40, 5)
  assert.equal(text(t), '1\n2\n3\n4\n5')
})

test('搜索过滤并高亮命中段', () => {
  const t = new VtTerminal(40, 10)
  t.feed('alpha\r\nbeta\r\nalphabet')
  const lines = t.renderLines(50, 'alpha')
  assert.equal(lines.length, 2)
  const hit = lines[0].runs.find((r) => r.text === 'alpha')
  assert.equal(hit?.bg, '#4f46e5')
})

test('光标块叠加在光标格', () => {
  const t = new VtTerminal(40, 10)
  t.feed('ab')
  const runs = t.renderLines(50, '')[0].runs
  const cursor = runs[runs.length - 1]
  assert.equal(cursor.text, ' ')
  assert.equal(cursor.bg, '#d8d8dc')
})

test('estimateSize 按字宽估算并夹紧', () => {
  const s = estimateSize(1060, 720, 150, 0)
  assert.ok(s.cols >= 120 && s.cols <= 140, String(s.cols))
  assert.ok(s.rows >= 28 && s.rows <= 34, String(s.rows))
  const narrow = estimateSize(720, 480, 150, 300)
  assert.ok(narrow.cols >= 40)
})
