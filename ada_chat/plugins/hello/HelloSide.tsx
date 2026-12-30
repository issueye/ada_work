import { Button, Column, Row, Show, Spacer, Text, reactive } from "mygo/ui"
import { host, onEvent } from "mygo/go"

export default function HelloSide(props: any) {
  // 样式走 class 类名:语义色(bg-panel/text-fg)随主题自动切换。
  const state = reactive({ sessions: 0, current: '正在读取会话…', notice: '', noticeError: false, busy: false, loaded: false, confirmInsert: false })
  // 只读宿主服务:能力必须写在 plugin.json 的 capabilities 里
  async function refresh() {
    try {
      state.sessions = (await host.dispatch("host.sessions.list")).length
      const cur = await host.dispatch("host.sessions.current")
      state.current = cur && cur.title ? '当前:' + cur.title : '未选择会话'
    } catch (e) {
      state.current = '宿主服务不可用: ' + (e && e.message ? e.message : e)
    } finally {
      state.loaded = true
    }
  }
  refresh()
  // 宿主切会话时广播 plugin.hello.session
  onEvent("plugin.hello.session", () => refresh())
  // 示例也走批2口径:往会话追加消息先内联武装确认,busy 禁用防重复,
  // 成功/失败就地报在按钮旁(noticeError 区分颜色)。
  async function insert() {
    if (state.busy || !state.loaded) return
    if (!state.confirmInsert) { state.confirmInsert = true; return }
    state.confirmInsert = false
    state.busy = true
    try {
      await host.dispatch("host.chat.append", '这条消息来自插件(host.chat.append)')
      // 反馈单独一行,不覆盖当前会话名。
      state.notice = '已插入一条消息'
      state.noticeError = false
    } catch (e) {
      state.notice = '插入失败:' + String(e && e.message ? e.message : e)
      state.noticeError = true
    } finally {
      state.busy = false
    }
  }
  return (
    <Column class="gap-1 p-1.5 rounded-md bg-panel">
      <Row class="gap-1.5 items-center">
        <Text class="text-[13px] font-semibold text-fg">示例插件</Text>
        <Spacer />
        <Text class="text-[12px] text-muted">{state.loaded ? state.sessions + ' 个会话' : '读取中…'}</Text>
      </Row>
      <Text class="text-[12px] text-muted">{state.current}</Text>
      <Show when={state.notice !== ''}>
        <Text class={() => "text-[12px]" + (state.noticeError ? " text-error-text" : " text-success-text")}>{state.notice}</Text>
      </Show>
      <Button disabled={!state.loaded || state.busy} onClick={insert}>{state.busy ? '插入中…' : (state.confirmInsert ? '确认插入到当前会话' : '插入一条消息')}</Button>
    </Column>
  )
}

