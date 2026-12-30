import { Button, reactive, toast } from "mygo/ui"
import { host } from "mygo/go"

export default function HelloComposer(props: any) {
  const state = reactive({ busy: false, confirmInsert: false })
  // 与侧栏示例同口径:先武装确认再追加,busy 禁用防重复,成功/失败 toast。
  async function insert() {
    if (state.busy) return
    if (!state.confirmInsert) { state.confirmInsert = true; return }
    state.confirmInsert = false
    state.busy = true
    try {
      // 与侧栏同一个宿主能力;两个槽位共用一份白名单
      await host.dispatch("host.chat.append", '输入框旁的动作(composer.action)')
      toast('已插入一条消息')
    } catch (e) {
      toast('插入失败:' + String(e && e.message ? e.message : e))
    } finally {
      state.busy = false
    }
  }
  return (
    <Button disabled={state.busy} label="示例插件:插入一条消息" tooltip="示例插件:往当前会话插入一条消息" onClick={insert}>{state.busy ? '插入中…' : (state.confirmInsert ? '确认插入' : '示例插件')}</Button>
  )
}

