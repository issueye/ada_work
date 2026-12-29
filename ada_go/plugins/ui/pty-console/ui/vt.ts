// vt.ts 是 PTY 控制台内置的 VT100/xterm 风格终端模拟器（纯 TS、无外部依赖）。
//
// 为什么自己写：插件 UI 是 ada_t 受限 TSX，没有 xterm.js 这类 DOM 终端可用；
// 宿主只推原始输出字节流。旧界面把 ANSI/OSC/回车全部剥掉，颜色、进度条原位
// 刷新、全屏程序（vim/htop/PSReadLine）全被打散。这里维护一块 cols×rows
// 屏幕 + 回滚缓冲，解析 SGR 颜色/粗体/下划线、光标定位、清屏/清行、滚动
// 区域、备用屏与 DEC 线条字符集，再把每行压成样式 run 交给模板渲染。
//
// 解析器是有状态的：宿主按 4KiB 分片推输出，转义序列可能被切在两片之间，
// feed() 必须能跨片续接（状态机字段不随单次 feed 重置）。

export type VtRun = {
  text: string
  fg: string
  bg: string
  bold: boolean
  italic: boolean
  underline: boolean
}

export type VtLine = {
  // key 供模板 a-for 复用行元素：回滚行用绝对行号，屏幕行同理。
  key: string
  runs: VtRun[]
  text: string
}

type Style = {
  fg: string // '' = 默认前景
  bg: string // '' = 默认背景（终端底色）
  bold: boolean
  dim: boolean
  italic: boolean
  underline: boolean
  strike: boolean
  inverse: boolean
  hidden: boolean
}

type Cell = {
  ch: string // '' = 宽字符的右半格
  st: Style
}

export const VT_DEFAULT_FG = '#d8d8dc'
export const VT_DEFAULT_BG = '#17181d'
// 终端面恒深色(不随宿主明暗),弱字走 VT 自有令牌而非宿主 tertiary:
// 浅色宿主的 tertiary 压在深色终端底上对比不足。
export const VT_DIM_FG = '#9b9ba2'
const VT_CURSOR_BG = '#d8d8dc'
const VT_CURSOR_FG = '#17181d'
const VT_MATCH_BG = '#4f46e5'
const VT_MATCH_FG = '#ffffff'

const MAX_SCROLLBACK = 3000

// xterm 256 色板：前 16 色用偏柔和的深色终端配色（与设计稿一致），
// 16–231 是 6×6×6 色立方，232–255 是灰阶。
const BASE16 = [
  '#3f3f46', '#f87171', '#4ade80', '#facc15',
  '#60a5fa', '#c084fc', '#22d3ee', '#d4d4d8',
  '#71717a', '#fca5a5', '#86efac', '#fde68a',
  '#93c5fd', '#d8b4fe', '#67e8f9', '#fafafa',
]

export function paletteColor(n: number): string {
  if (n < 0) return ''
  if (n < 16) return BASE16[n]
  if (n < 232) {
    const v = n - 16
    const step = (x: number) => (x === 0 ? 0 : 55 + x * 40)
    const r = step(Math.floor(v / 36))
    const g = step(Math.floor((v % 36) / 6))
    const b = step(v % 6)
    return rgbHex(r, g, b)
  }
  if (n < 256) {
    const v = 8 + (n - 232) * 10
    return rgbHex(v, v, v)
  }
  return ''
}

function rgbHex(r: number, g: number, b: number): string {
  const h = (x: number) => Math.max(0, Math.min(255, Math.round(x))).toString(16).padStart(2, '0')
  return '#' + h(r) + h(g) + h(b)
}

// dim（SGR 2）没有独立的透明度通道，把前景往终端底色混一半近似。
function dimColor(hex: string): string {
  const parse = (s: string, i: number) => parseInt(s.slice(i, i + 2), 16)
  if (!/^#[0-9a-f]{6}$/i.test(hex)) return hex
  const mix = (a: number, b: number) => Math.round(a * 0.55 + b * 0.45)
  return rgbHex(
    mix(parse(hex, 1), parse(VT_DEFAULT_BG, 1)),
    mix(parse(hex, 3), parse(VT_DEFAULT_BG, 3)),
    mix(parse(hex, 5), parse(VT_DEFAULT_BG, 5)),
  )
}

// charWidth 是东亚宽字符/组合字符的列宽近似：CJK、全角、emoji 占 2 列，
// 组合记号与零宽字符占 0 列，其余 1 列。不引 wcwidth 表，覆盖常用区间。
export function charWidth(cp: number): number {
  if (cp === 0) return 0
  if (cp < 32 || (cp >= 0x7f && cp < 0xa0)) return 0
  if (
    (cp >= 0x300 && cp <= 0x36f) || // 组合变音符号
    (cp >= 0x483 && cp <= 0x489) ||
    (cp >= 0x591 && cp <= 0x5bd) ||
    cp === 0x200b || cp === 0x200d || cp === 0xfe0f || cp === 0xfeff
  ) return 0
  if (
    (cp >= 0x1100 && cp <= 0x115f) || // 谚文字母
    (cp >= 0x2e80 && cp <= 0xa4cf) || // CJK 部首/汉字/假名
    (cp >= 0xac00 && cp <= 0xd7a3) || // 谚文音节
    (cp >= 0xf900 && cp <= 0xfaff) || // CJK 兼容汉字
    (cp >= 0xfe30 && cp <= 0xfe6f) || // CJK 兼容形式
    (cp >= 0xff00 && cp <= 0xff60) || // 全角
    (cp >= 0xffe0 && cp <= 0xffe6) ||
    (cp >= 0x1f300 && cp <= 0x1f64f) || // emoji
    (cp >= 0x1f900 && cp <= 0x1f9ff) ||
    (cp >= 0x20000 && cp <= 0x3fffd) // CJK 扩展 B+
  ) return 2
  return 1
}

// DEC 特殊图形字符集（ESC ( 0）：ncurses/htop 的边框靠它画。
const DEC_GRAPHICS: Record<string, string> = {
  '`': '◆', a: '▒', b: '␉', c: '␌', d: '␍', e: '␊', f: '°', g: '±',
  h: '␤', i: '␋', j: '┘', k: '┐', l: '┌', m: '└', n: '┼', o: '⎺',
  p: '⎻', q: '─', r: '⎼', s: '⎽', t: '├', u: '┤', v: '┴', w: '┬',
  x: '│', y: '≤', z: '≥', '{': 'π', '|': '≠', '}': '£', '~': '·',
  _: ' ',
}

function defaultStyle(): Style {
  return {
    fg: '', bg: '', bold: false, dim: false, italic: false,
    underline: false, strike: false, inverse: false, hidden: false,
  }
}

const BLANK_STYLE = defaultStyle()

type ParserState = 'ground' | 'esc' | 'csi' | 'osc' | 'str' | 'charset' | 'esc-inter'

export class VtTerminal {
  cols: number
  rows: number
  title = ''
  cursorVisible = true
  appCursorKeys = false // DECCKM：方向键发 ESC O A 而不是 ESC [ A
  bracketedPaste = false

  private scrollback: Cell[][] = []
  private screen: Cell[][] = []
  private altScreen: Cell[][] | null = null
  private mainSaved: { screen: Cell[][]; x: number; y: number } | null = null
  private cx = 0
  private cy = 0
  private savedX = 0
  private savedY = 0
  private savedStyle: Style = defaultStyle()
  private style: Style = defaultStyle()
  private scrollTop = 0
  private scrollBottom: number
  private pendingWrap = false
  private insertMode = false
  private wrapMode = true
  private newlineMode = false
  private charsetG0 = 'B'
  private charsetG1 = 'B'
  private activeCharset = 0 // 0=G0 1=G1
  private charsetTarget = 0
  private lastChar = ''

  private state: ParserState = 'ground'
  private csiParams = ''
  private csiPrivate = ''
  private csiInter = ''
  private oscBuf = ''
  private escInter = ''

  constructor(cols: number, rows: number) {
    this.cols = Math.max(20, cols || 100)
    this.rows = Math.max(5, rows || 30)
    this.scrollBottom = this.rows - 1
    this.screen = this.blankScreen()
  }

  private blankScreen(): Cell[][] {
    const out: Cell[][] = []
    for (let i = 0; i < this.rows; i++) out.push([])
    return out
  }

  private blankCell(): Cell {
    // BCE：擦除区域用当前背景色填充（vim 的状态栏/选中区靠这个）。
    if (this.style.bg === '') return { ch: ' ', st: BLANK_STYLE }
    return { ch: ' ', st: { ...BLANK_STYLE, bg: this.style.bg } }
  }

  private line(y: number): Cell[] {
    return this.screen[y] || []
  }

  private cellAt(x: number, y: number): Cell {
    const row = this.line(y)
    return row[x] || { ch: ' ', st: BLANK_STYLE }
  }

  private setCell(x: number, y: number, cell: Cell): void {
    const row = this.screen[y]
    if (!row) return
    while (row.length < x) row.push({ ch: ' ', st: BLANK_STYLE })
    row[x] = cell
  }

  // resize 按新列行重排屏幕：变矮时顶部行进回滚（主屏），变宽/变窄只
  // 截断或留白，不做 reflow（与多数终端的保守行为一致，避免打散表格）。
  resize(cols: number, rows: number): void {
    cols = Math.max(20, Math.min(400, Math.round(cols) || this.cols))
    rows = Math.max(5, Math.min(200, Math.round(rows) || this.rows))
    if (cols === this.cols && rows === this.rows) return
    const wasFullRegion = this.scrollTop === 0 && this.scrollBottom === this.rows - 1
    this.cols = cols
    if (rows < this.rows) {
      // 收缩时优先丢光标上方的行进回滚，剩余从底部丢，保证光标行与
      // 提示符不被推进回滚后与光标错位。
      const drop = this.rows - rows
      const topDrop = Math.min(drop, this.cy)
      const removed = this.screen.splice(0, topDrop)
      if (!this.altScreen) this.pushScrollback(removed)
      if (drop > topDrop) this.screen.splice(this.screen.length - (drop - topDrop), drop - topDrop)
      this.cy -= topDrop
    } else if (rows > this.rows) {
      // 变高时优先把回滚尾部拉回屏幕，保持内容位置稳定。
      let add = rows - this.rows
      if (!this.altScreen && this.scrollback.length > 0) {
        const pull = Math.min(add, this.scrollback.length)
        const back = this.scrollback.splice(this.scrollback.length - pull, pull)
        this.screen = back.concat(this.screen)
        this.cy += pull
        add -= pull
      }
      for (let i = 0; i < add; i++) this.screen.push([])
    }
    this.rows = rows
    for (const row of this.screen) {
      if (row.length > cols) row.length = cols
    }
    this.cx = Math.min(this.cx, cols - 1)
    this.cy = Math.min(this.cy, rows - 1)
    this.pendingWrap = false
    if (wasFullRegion) {
      this.scrollTop = 0
      this.scrollBottom = rows - 1
    } else {
      this.scrollBottom = Math.min(this.scrollBottom, rows - 1)
      this.scrollTop = Math.min(this.scrollTop, this.scrollBottom)
    }
  }

  private pushScrollback(lines: Cell[][]): void {
    for (const l of lines) this.scrollback.push(l)
    if (this.scrollback.length > MAX_SCROLLBACK) {
      this.scrollback.splice(0, this.scrollback.length - MAX_SCROLLBACK)
    }
  }

  clearAll(): void {
    this.scrollback = []
    this.screen = this.blankScreen()
    this.cx = 0
    this.cy = 0
    this.pendingWrap = false
  }

  feed(text: string): void {
    const s = String(text || '')
    for (let i = 0; i < s.length; i++) {
      const ch = s[i]
      const cp = s.codePointAt(i) || 0
      if (cp > 0xffff) i++ // 代理对：一次取完整字符
      const full = String.fromCodePoint(cp)
      switch (this.state) {
        case 'ground': this.ground(full, cp); break
        case 'esc': this.escape(full); break
        case 'esc-inter': this.escapeInter(full); break
        case 'charset': this.charset(full); break
        case 'csi': this.csi(full); break
        case 'osc': this.osc(full); break
        case 'str': this.stringSeq(full); break
      }
    }
  }

  private ground(ch: string, cp: number): void {
    if (ch === '\x1b') { this.state = 'esc'; return }
    if (ch === '\r') { this.cx = 0; this.pendingWrap = false; return }
    if (ch === '\n' || ch === '\x0b' || ch === '\x0c') {
      if (this.newlineMode) this.cx = 0
      this.lineFeed()
      return
    }
    if (ch === '\b') { this.cx = Math.max(0, this.cx - 1); this.pendingWrap = false; return }
    if (ch === '\t') {
      this.cx = Math.min(this.cols - 1, (Math.floor(this.cx / 8) + 1) * 8)
      this.pendingWrap = false
      return
    }
    if (ch === '\x0e') { this.activeCharset = 1; return } // SO
    if (ch === '\x0f') { this.activeCharset = 0; return } // SI
    if (cp < 32 || cp === 0x7f) return // BEL/NUL/其它 C0 忽略
    let out = ch
    const cs = this.activeCharset === 0 ? this.charsetG0 : this.charsetG1
    if (cs === '0' && DEC_GRAPHICS[ch]) out = DEC_GRAPHICS[ch]
    this.putChar(out)
  }

  private putChar(ch: string): void {
    const w = charWidth(ch.codePointAt(0) || 0)
    if (w === 0) {
      // 组合字符贴到前一个格子上，不单独占列。
      const px = this.pendingWrap ? this.cx : this.cx - 1
      if (px >= 0) {
        const cell = this.cellAt(px, this.cy)
        if (cell.ch !== '' && cell.ch !== ' ') {
          this.setCell(px, this.cy, { ch: cell.ch + ch, st: cell.st })
        }
      }
      return
    }
    if (this.pendingWrap) {
      this.cx = 0
      this.lineFeed()
      this.pendingWrap = false
    }
    if (this.cx + w > this.cols) {
      if (!this.wrapMode) return
      this.cx = 0
      this.lineFeed()
    }
    if (this.insertMode) {
      const row = this.screen[this.cy]
      for (let k = 0; k < w; k++) row.splice(this.cx, 0, this.blankCell())
      if (row.length > this.cols) row.length = this.cols
    }
    this.setCell(this.cx, this.cy, { ch, st: this.style })
    if (w === 2) this.setCell(this.cx + 1, this.cy, { ch: '', st: this.style })
    this.lastChar = ch
    this.cx += w
    if (this.cx >= this.cols) {
      if (this.wrapMode) {
        this.cx = this.cols - 1
        this.pendingWrap = true
      } else {
        this.cx = this.cols - 1
      }
    }
  }

  private lineFeed(): void {
    this.pendingWrap = false
    if (this.cy === this.scrollBottom) {
      this.scrollUp(1, this.scrollTop, this.scrollBottom)
    } else if (this.cy < this.rows - 1) {
      this.cy++
    }
  }

  private scrollUp(n: number, top: number, bottom: number): void {
    for (let k = 0; k < n; k++) {
      const removed = this.screen.splice(top, 1)[0] || []
      if (top === 0 && !this.altScreen) this.pushScrollback([removed])
      this.screen.splice(bottom, 0, [])
    }
  }

  private scrollDown(n: number, top: number, bottom: number): void {
    for (let k = 0; k < n; k++) {
      this.screen.splice(bottom, 1)
      this.screen.splice(top, 0, [])
    }
  }

  private escape(ch: string): void {
    switch (ch) {
      case '[': this.state = 'csi'; this.csiParams = ''; this.csiPrivate = ''; this.csiInter = ''; return
      case ']': this.state = 'osc'; this.oscBuf = ''; return
      case 'P': case 'X': case '^': case '_': this.state = 'str'; return // DCS/SOS/PM/APC 整段吞掉
      case '(': this.charsetTarget = 0; this.state = 'charset'; return
      case ')': this.charsetTarget = 1; this.state = 'charset'; return
      case '*': case '+': this.state = 'charset'; this.charsetTarget = -1; return
      case '7': this.saveCursor(); break
      case '8': this.restoreCursor(); break
      case 'D': this.lineFeed(); break // IND
      case 'E': this.cx = 0; this.lineFeed(); break // NEL
      case 'M': // RI 反向换行
        this.pendingWrap = false
        if (this.cy === this.scrollTop) this.scrollDown(1, this.scrollTop, this.scrollBottom)
        else if (this.cy > 0) this.cy--
        break
      case 'H': break // HTS 制表位设置，忽略（固定 8 列）
      case 'c': this.reset(); break // RIS
      case '=': case '>': break // 应用键盘模式，输入侧不区分
      case '\\': break // ST（孤立出现时忽略）
      case '#': this.escInter = '#'; this.state = 'esc-inter'; return
      default:
        if (ch >= ' ' && ch <= '/') { this.escInter = ch; this.state = 'esc-inter'; return }
        break
    }
    this.state = 'ground'
  }

  private escapeInter(_ch: string): void {
    // ESC # 8（DECALN 填 E）等中间字节序列整段忽略，不打散屏幕。
    this.state = 'ground'
  }

  private charset(ch: string): void {
    if (this.charsetTarget === 0) this.charsetG0 = ch
    else if (this.charsetTarget === 1) this.charsetG1 = ch
    this.state = 'ground'
  }

  private osc(ch: string): void {
    if (ch === '\x07') { this.finishOsc(); this.state = 'ground'; return }
    if (ch === '\x1b') { this.finishOsc(); this.state = 'esc'; return }
    if (this.oscBuf.length < 4096) this.oscBuf += ch
  }

  private finishOsc(): void {
    const semi = this.oscBuf.indexOf(';')
    if (semi < 0) return
    const code = this.oscBuf.slice(0, semi)
    // OSC 0/2 是窗口标题；shell/ssh 常用它报当前目录与命令，标签改名未
    // 手动设置时可参考。OSC 52 剪贴板不自动执行（不让远程输出写剪贴板）。
    if (code === '0' || code === '2') this.title = this.oscBuf.slice(semi + 1)
    this.oscBuf = ''
  }

  private stringSeq(ch: string): void {
    if (ch === '\x07') { this.state = 'ground'; return }
    if (ch === '\x1b') this.state = 'esc'
  }

  private csi(ch: string): void {
    const cp = ch.codePointAt(0) || 0
    if (cp >= 0x30 && cp <= 0x3f) { // 参数字节 0-9 ; : < = > ?
      if (ch === '?' || ch === '>' || ch === '=' || ch === '<') this.csiPrivate += ch
      else this.csiParams += ch
      return
    }
    if (cp >= 0x20 && cp <= 0x2f) { this.csiInter += ch; return } // 中间字节
    if (cp >= 0x40 && cp <= 0x7e) {
      this.dispatchCsi(ch)
      this.state = 'ground'
      return
    }
    // 序列中途出现控制字符：按 xterm 习惯先执行控制再继续收集。
    if (ch === '\r' || ch === '\n' || ch === '\b' || ch === '\t') this.ground(ch, cp)
    else if (ch === '\x1b') this.state = 'esc'
  }

  private params(def: number): number[] {
    if (this.csiParams === '') return [def]
    return this.csiParams.split(';').map((p) => {
      if (p === '') return def
      const n = parseInt(p, 10)
      return Number.isNaN(n) ? def : n
    })
  }

  private param(i: number, def: number): number {
    const ps = this.params(def)
    const v = ps[i]
    return v === undefined || v === 0 ? def : v
  }

  private dispatchCsi(final: string): void {
    const priv = this.csiPrivate.includes('?')
    switch (final) {
      case 'A': this.cy = Math.max(0, this.cy - this.param(0, 1)); this.pendingWrap = false; break
      case 'B': case 'e': this.cy = Math.min(this.rows - 1, this.cy + this.param(0, 1)); this.pendingWrap = false; break
      case 'C': case 'a': this.cx = Math.min(this.cols - 1, this.cx + this.param(0, 1)); this.pendingWrap = false; break
      case 'D': this.cx = Math.max(0, this.cx - this.param(0, 1)); this.pendingWrap = false; break
      case 'E': this.cy = Math.min(this.rows - 1, this.cy + this.param(0, 1)); this.cx = 0; this.pendingWrap = false; break
      case 'F': this.cy = Math.max(0, this.cy - this.param(0, 1)); this.cx = 0; this.pendingWrap = false; break
      case 'G': case '`': this.cx = Math.min(this.cols - 1, this.param(0, 1) - 1); this.pendingWrap = false; break
      case 'H': case 'f':
        this.cy = Math.min(this.rows - 1, this.param(0, 1) - 1)
        this.cx = Math.min(this.cols - 1, this.param(1, 1) - 1)
        this.pendingWrap = false
        break
      case 'd': this.cy = Math.min(this.rows - 1, this.param(0, 1) - 1); this.pendingWrap = false; break
      case 'I': this.cx = Math.min(this.cols - 1, this.cx + this.param(0, 1) * 8); break
      case 'Z': this.cx = Math.max(0, this.cx - this.param(0, 1) * 8); break
      case 'J': this.eraseInDisplay(this.params(0)[0] || 0); break
      case 'K': this.eraseInLine(this.params(0)[0] || 0); break
      case 'X': { // ECH 擦除字符
        const n = this.param(0, 1)
        for (let x = this.cx; x < Math.min(this.cols, this.cx + n); x++) this.setCell(x, this.cy, this.blankCell())
        break
      }
      case 'P': { // DCH 删除字符
        const row = this.screen[this.cy]
        row.splice(this.cx, this.param(0, 1))
        break
      }
      case '@': { // ICH 插入空白
        const row = this.screen[this.cy]
        const n = this.param(0, 1)
        for (let k = 0; k < n; k++) row.splice(this.cx, 0, this.blankCell())
        if (row.length > this.cols) row.length = this.cols
        break
      }
      case 'L': // IL 在滚动区域内插入行
        if (this.cy >= this.scrollTop && this.cy <= this.scrollBottom) {
          this.scrollDown(this.param(0, 1), this.cy, this.scrollBottom)
        }
        break
      case 'M': // DL 删除行
        if (this.cy >= this.scrollTop && this.cy <= this.scrollBottom) {
          const n = this.param(0, 1)
          for (let k = 0; k < n; k++) {
            this.screen.splice(this.cy, 1)
            this.screen.splice(this.scrollBottom, 0, [])
          }
        }
        break
      case 'S': this.scrollUp(this.param(0, 1), this.scrollTop, this.scrollBottom); break
      case 'T':
        if (this.params(0).length <= 1) this.scrollDown(this.param(0, 1), this.scrollTop, this.scrollBottom)
        break
      case 'b': { // REP 重复上一字符
        const n = this.param(0, 1)
        for (let k = 0; k < n && this.lastChar; k++) this.putChar(this.lastChar)
        break
      }
      case 'm': this.sgr(); break
      case 'r': { // DECSTBM 滚动区域
        const top = this.param(0, 1) - 1
        const bottom = this.param(1, this.rows) - 1
        if (top < bottom && bottom < this.rows) {
          this.scrollTop = top
          this.scrollBottom = bottom
        } else {
          this.scrollTop = 0
          this.scrollBottom = this.rows - 1
        }
        this.cx = 0
        this.cy = 0
        this.pendingWrap = false
        break
      }
      case 's': this.saveCursor(); break
      case 'u':
        if (this.csiInter === '') this.restoreCursor()
        break
      case 'h': this.setMode(true, priv); break
      case 'l': this.setMode(false, priv); break
      default: break // DA/DSR/光标形状等查询与设置一律忽略，不回写 PTY
    }
  }

  private eraseInDisplay(mode: number): void {
    if (mode === 0) {
      this.eraseInLine(0)
      for (let y = this.cy + 1; y < this.rows; y++) this.screen[y] = []
    } else if (mode === 1) {
      this.eraseInLine(1)
      for (let y = 0; y < this.cy; y++) this.screen[y] = []
    } else if (mode === 2) {
      // 清屏但不进回滚：全屏程序重绘不该把旧帧塞进历史。
      this.screen = this.blankScreen()
    } else if (mode === 3) {
      this.scrollback = []
      this.screen = this.blankScreen()
    }
  }

  private eraseInLine(mode: number): void {
    const row = this.screen[this.cy]
    if (mode === 0) {
      row.length = Math.min(row.length, this.cx)
      if (this.style.bg !== '') {
        for (let x = this.cx; x < this.cols; x++) this.setCell(x, this.cy, this.blankCell())
      }
    } else if (mode === 1) {
      for (let x = 0; x <= this.cx; x++) this.setCell(x, this.cy, this.blankCell())
    } else if (mode === 2) {
      this.screen[this.cy] = []
      if (this.style.bg !== '') {
        for (let x = 0; x < this.cols; x++) this.setCell(x, this.cy, this.blankCell())
      }
    }
  }

  private saveCursor(): void {
    this.savedX = this.cx
    this.savedY = this.cy
    this.savedStyle = this.style
  }

  private restoreCursor(): void {
    this.cx = Math.min(this.cols - 1, this.savedX)
    this.cy = Math.min(this.rows - 1, this.savedY)
    this.style = this.savedStyle
    this.pendingWrap = false
  }

  private setMode(on: boolean, priv: boolean): void {
    const modes = this.params(0)
    for (const mode of modes) {
      if (!priv) {
        if (mode === 4) this.insertMode = on
        else if (mode === 20) this.newlineMode = on
        continue
      }
      switch (mode) {
        case 1: this.appCursorKeys = on; break
        case 7: this.wrapMode = on; break
        case 25: this.cursorVisible = on; break
        case 47: case 1047: this.switchAlt(on, mode === 1047); break
        case 1048: if (on) this.saveCursor(); else this.restoreCursor(); break
        case 1049:
          if (on) { this.saveCursor(); this.switchAlt(true, true) }
          else { this.switchAlt(false, false); this.restoreCursor() }
          break
        case 2004: this.bracketedPaste = on; break
        default: break // 鼠标上报/焦点事件等不实现，忽略不报错
      }
    }
  }

  private switchAlt(on: boolean, clear: boolean): void {
    if (on && !this.altScreen) {
      this.mainSaved = { screen: this.screen, x: this.cx, y: this.cy }
      this.altScreen = this.blankScreen()
      this.screen = this.altScreen
      this.cx = 0
      this.cy = 0
      this.scrollTop = 0
      this.scrollBottom = this.rows - 1
    } else if (!on && this.altScreen) {
      this.altScreen = null
      if (this.mainSaved) {
        this.screen = this.mainSaved.screen
        this.cx = this.mainSaved.x
        this.cy = this.mainSaved.y
        this.mainSaved = null
      } else {
        this.screen = this.blankScreen()
      }
      this.scrollTop = 0
      this.scrollBottom = this.rows - 1
    } else if (on && clear) {
      this.screen = this.blankScreen()
      this.altScreen = this.screen
    }
    this.pendingWrap = false
  }

  get inAltScreen(): boolean {
    return this.altScreen !== null
  }

  private reset(): void {
    this.style = defaultStyle()
    this.charsetG0 = 'B'
    this.charsetG1 = 'B'
    this.activeCharset = 0
    this.insertMode = false
    this.wrapMode = true
    this.newlineMode = false
    this.cursorVisible = true
    this.appCursorKeys = false
    this.scrollTop = 0
    this.scrollBottom = this.rows - 1
    if (this.altScreen) this.switchAlt(false, false)
    this.screen = this.blankScreen()
    this.cx = 0
    this.cy = 0
    this.pendingWrap = false
  }

  private sgr(): void {
    const raw = this.csiParams === '' ? [0] : this.csiParams.split(';').map((p) => (p === '' ? 0 : parseInt(p, 10)))
    const st: Style = { ...this.style }
    for (let i = 0; i < raw.length; i++) {
      const n = raw[i]
      if (n === 0) Object.assign(st, defaultStyle())
      else if (n === 1) st.bold = true
      else if (n === 2) st.dim = true
      else if (n === 3) st.italic = true
      else if (n === 4) {
        st.underline = true
        // 4:3 等冒号下划线样式在参数里以 ':' 分隔，parseInt 已截断，忽略细节。
      } else if (n === 7) st.inverse = true
      else if (n === 8) st.hidden = true
      else if (n === 9) st.strike = true
      else if (n === 21 || n === 22) { st.bold = false; st.dim = false }
      else if (n === 23) st.italic = false
      else if (n === 24) st.underline = false
      else if (n === 27) st.inverse = false
      else if (n === 28) st.hidden = false
      else if (n === 29) st.strike = false
      else if (n >= 30 && n <= 37) st.fg = paletteColor(n - 30)
      else if (n === 38 || n === 48 || n === 58) {
        const isFg = n === 38
        const kind = raw[i + 1]
        if (kind === 5 && raw[i + 2] !== undefined) {
          if (n !== 58) { if (isFg) st.fg = paletteColor(raw[i + 2]); else st.bg = paletteColor(raw[i + 2]) }
          i += 2
        } else if (kind === 2 && raw[i + 4] !== undefined) {
          if (n !== 58) {
            const c = rgbHex(raw[i + 2], raw[i + 3], raw[i + 4])
            if (isFg) st.fg = c; else st.bg = c
          }
          i += 4
        }
      } else if (n === 39) st.fg = ''
      else if (n >= 40 && n <= 47) st.bg = paletteColor(n - 40)
      else if (n === 49) st.bg = ''
      else if (n >= 90 && n <= 97) st.fg = paletteColor(n - 90 + 8)
      else if (n >= 100 && n <= 107) st.bg = paletteColor(n - 100 + 8)
      // 5 闪烁、26/50–55 等不渲染，直接忽略。
    }
    this.style = st
  }

  // —— 渲染模型 ——

  private lineText(cells: Cell[]): string {
    let out = ''
    for (const c of cells) out += c.ch === '' ? '' : c.ch
    return out.replace(/\s+$/, '')
  }

  private allLines(): Cell[][] {
    return this.scrollback.concat(this.screen)
  }

  // plainText 是当前回滚+屏幕的纯文本（复制/搜索计数用），尾部空行裁掉。
  plainText(): string {
    const lines = this.allLines().map((l) => this.lineText(l))
    while (lines.length > 0 && lines[lines.length - 1] === '') lines.pop()
    return lines.join('\n')
  }

  get totalLines(): number {
    return this.scrollback.length + this.rows
  }

  // renderLines 产出模板要画的行：无搜索时取尾部 maxLines 行并叠加光标块；
  // 有搜索词时只留命中行并高亮命中段（同时充当过滤视图）。
  renderLines(maxLines: number, query: string): VtLine[] {
    const all = this.allLines()
    const q = (query || '').trim().toLowerCase()
    const cursorAbs = this.scrollback.length + this.cy
    const out: VtLine[] = []
    if (q !== '') {
      for (let i = 0; i < all.length; i++) {
        const text = this.lineText(all[i])
        if (!text.toLowerCase().includes(q)) continue
        out.push({ key: 'l' + i, runs: this.buildRuns(all[i], -1, q), text })
        if (out.length >= maxLines) break
      }
      return out
    }
    // 尾部空屏行不画，但光标所在行必须保留（光标块要可见）。
    let end = all.length
    while (end > cursorAbs + 1 && this.lineText(all[end - 1]) === '') end--
    const start = Math.max(0, end - maxLines)
    for (let i = start; i < end; i++) {
      const cursorCol = i === cursorAbs && this.cursorVisible ? this.cx : -1
      out.push({ key: 'l' + i, runs: this.buildRuns(all[i], cursorCol, ''), text: this.lineText(all[i]) })
    }
    return out
  }

  private buildRuns(cells: Cell[], cursorCol: number, query: string): VtRun[] {
    // 先展开成逐格的已解析样式，再合并同样式相邻格；光标/搜索高亮在
    // 逐格层覆盖，避免 run 切分逻辑到处打补丁。
    const text = this.lineText(cells)
    const matchAt = new Set<number>()
    if (query !== '') {
      const lower = text.toLowerCase()
      let from = 0
      for (;;) {
        const hit = lower.indexOf(query, from)
        if (hit < 0) break
        for (let k = hit; k < hit + query.length; k++) matchAt.add(k)
        from = hit + Math.max(1, query.length)
      }
    }
    const runs: VtRun[] = []
    let textIdx = 0
    const width = Math.max(cells.length, cursorCol + 1)
    for (let x = 0; x < width; x++) {
      const cell = cells[x] || { ch: ' ', st: BLANK_STYLE }
      if (cell.ch === '') continue // 宽字符右半格不单独出 run
      const st = cell.st
      let fg = st.fg || VT_DEFAULT_FG
      let bg = st.bg || VT_DEFAULT_BG
      if (st.inverse) { const t = fg; fg = bg; bg = t }
      if (st.dim) fg = dimColor(fg)
      if (st.hidden) fg = bg
      if (matchAt.has(textIdx)) { fg = VT_MATCH_FG; bg = VT_MATCH_BG }
      if (x === cursorCol) { fg = VT_CURSOR_FG; bg = VT_CURSOR_BG }
      const ch = cell.ch
      textIdx += ch.length
      const last = runs[runs.length - 1]
      if (
        last && last.fg === fg && last.bg === bg &&
        last.bold === st.bold && last.italic === st.italic &&
        last.underline === (st.underline || st.strike)
      ) {
        last.text += ch
      } else {
        runs.push({
          text: ch, fg, bg, bold: st.bold, italic: st.italic,
          underline: st.underline || st.strike,
        })
      }
    }
    // 行尾纯空白 run 不画（省元素），但带背景色的尾部要保留（状态栏）。
    while (runs.length > 0) {
      const last = runs[runs.length - 1]
      if (last.bg === VT_DEFAULT_BG && last.text.trim() === '') runs.pop()
      else break
    }
    if (runs.length === 0) {
      runs.push({ text: ' ', fg: VT_DEFAULT_FG, bg: VT_DEFAULT_BG, bold: false, italic: false, underline: false })
    }
    return runs
  }
}

// estimateSize 按窗口像素尺寸估算终端列行：等宽字体 13px 时字宽约
// 0.6em=7.8px，行高与模板固定 18px 对齐。chrome 是页头/标签/输入条/
// 状态行占掉的固定高度，调用方按当前展开面板传入。
export function estimateSize(
  winW: number,
  winH: number,
  chromeH: number,
  sideW: number,
): { cols: number; rows: number } {
  const charW = 7.8
  const lineH = 18
  const padX = 32 + 20 // 窗口左右内边距 + 终端区内边距
  const cols = Math.floor((winW - padX - sideW) / charW)
  const rows = Math.floor((winH - chromeH) / lineH)
  return {
    cols: Math.max(40, Math.min(300, cols || 100)),
    rows: Math.max(10, Math.min(120, rows || 30)),
  }
}
