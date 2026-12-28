import { Button, Column, Row, Spacer, Text, reactive } from "mygo/ui"
import { host, onEvent } from "mygo/go"

export default function HelloSide(props: any) {
  // 样式走 class 类名:语义色(bg-panel/text-fg)随主题自动切换。
  const state = reactive({ sessions: 0, current: '未选择会话' })
  // 只读宿主服务:能力必须写在 plugin.json 的 capabilities 里
  async function refresh() {
    try {
      state.sessions = (await host.dispatch("host.sessions.list")).length
      const cur = await host.dispatch("host.sessions.current")
      state.current = cur && cur.title ? '当前:' + cur.title : '未选择会话'
    } catch (e) {
      state.current = '宿主服务不可用: ' + (e && e.message ? e.message : e)
    }
  }
  refresh()
  // 宿主切会话时广播 plugin.hello.session
  onEvent("plugin.hello.session", () => refresh())
  async function insert() {
    try {
      await host.dispatch("host.chat.append", '这条消息来自插件(host.chat.append)')
      state.current = '已插入一条消息'
    } catch (e) {
      state.current = String(e && e.message ? e.message : e)
    }
  }
  return (
    <Column class="gap-1 p-1.5 rounded-md bg-panel">
      <Row class="gap-1.5 items-center">
        <Text class="font-bold text-fg">示例插件</Text>
        <Spacer />
        <Text class="text-[12px] text-muted">
          {state.sessions}
           个会话
        </Text>
      </Row>
      <Text class="text-[12px] text-muted">{state.current}</Text>
      <Button onClick={insert}>插入一条消息</Button>
    </Column>
  )
}

