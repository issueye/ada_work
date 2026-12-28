import { Button } from "mygo/ui"
import { host, useSignal } from "mygo/go"

export default function HelloComposer(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  async function insert() {
    // 与侧栏同一个宿主能力;两个槽位共用一份白名单
    await host.dispatch("host.chat.append", '输入框旁的动作(composer.action)')
  }
  return (
    <Button onClick={insert}>插件按钮</Button>
  )
}

