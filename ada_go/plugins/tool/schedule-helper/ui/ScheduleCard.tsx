import { Button, Column, Divider, For, PrimaryButton, Row, ScrollView, Show, Spacer, Text, TextInput, reactive, toast } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"

export default function ScheduleCard(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const state = reactive({
    hasBot: false,
    workspace: '',
    path: '',
    pathText: '',
    error: '',
    tasks: [],
    status: '',
    newTitle: '',
    newCron: '',
    newPrompt: '',
    formError: '',
  })

  function apply(info) {
    if (!info) {
      state.hasBot = false
      state.pathText = ''
      state.error = '宿主没有返回定时任务'
      return
    }
    state.hasBot = !!info.hasBot
    state.workspace = info.workspace || ''
    state.path = info.path || ''
    state.pathText = state.hasBot ? state.path : '先选择一个会话'
    state.error = info.error || ''
    state.tasks = info.tasks || []
  }

  async function reload() {
    apply(await host.dispatch("host.schedule.get"))
  }

  function refresh() {
    state.status = ''
    reload()
  }

  // meta 只做拼接:cron 合法性、下次触发与上次运行都由宿主算好,
  // 插件这边再写一遍 cron 解析就会和宿主的结论漂移。
  function meta(t) {
    let text = t.cron
    if (t.cronBad) {
      text += ' · cron 非法'
    } else if (t.enabled) {
      if (t.nextAt) text += ' · 下次 ' + t.nextAt
    } else {
      text += ' · 已停用'
    }
    if (t.lastRunAt) {
      text += ' · 上次 ' + t.lastRunAt
      if (t.lastError) text += '(' + t.lastError + ')'
    }
    return text
  }

  async function add() {
    state.formError = ''
    if (state.newPrompt.trim() === '') {
      state.formError = '内容不能为空'
      return
    }
    try {
      apply(await host.dispatch("host.schedule.add", {
        title: state.newTitle.trim(),
        cron: state.newCron.trim(),
        prompt: state.newPrompt.trim(),
      }))
      state.newTitle = ''
      state.newCron = ''
      state.newPrompt = ''
      state.status = ''
      toast('已添加定时任务')
    } catch (e) {
      // 校验失败(cron 非法、超过上限)由 App 给出原因,直接显示在表单里。
      state.formError = String(e)
    }
  }

  async function remove(t) {
    try {
      apply(await host.dispatch("host.schedule.delete", t.id))
      toast('定时任务已删除')
    } catch (e) {
      state.status = '删除失败: ' + String(e)
    }
  }

  async function toggle(t) {
    try {
      const r = await host.dispatch("host.schedule.toggle", t.id)
      // 只改这一行:整表重读会把用户正在填的新建表单状态冲掉。
      for (const x of state.tasks) {
        if (x.id === r.id) x.enabled = !!r.enabled
      }
      reload()
    } catch (e) {
      state.status = '启停失败: ' + String(e)
    }
  }

  async function run(t) {
    try {
      apply(await host.dispatch("host.schedule.run", t.id))
      toast('已触发一轮')
    } catch (e) {
      state.status = '没有跑起来: ' + String(e)
    }
  }

  reload()
  onEvent("plugin.schedule-helper.session", reload)
  // 整页(page.main)由宿主统一开关与返回;每次进入或会话切换都重新读取清单。
  onEvent("plugin.schedule-helper.open", function () {
    state.status = ''
    state.formError = ''
    reload()
  })
  return (
    /* 定时任务整页(page.main):页头与返回栏由宿主画,这里只画内容。
    到点由这台电脑打开机器人在工作区里跑一轮;关掉窗口后不再触发。
    统一骨架:行式列表 + 发丝线,不套卡片。 */
    <Column style={{ width: "fill", height: "fill", gap: 0 }}>
      <ScrollView style={{ height: "fill", flexGrow: 1, minHeight: 0 }}>
        <Column style={{ padding: "16,24", gap: 16 }}>
          <Row style={{ justifyContent: "space-between", alignItems: "center", gap: 8 }}>
            <Text style={{ fontSize: 12, singleLine: true, flexGrow: 1, flexBasis: 0, minWidth: 0, color: theme().tertiary }}>{state.pathText}</Text>
            <Button onClick={refresh}>刷新</Button>
          </Row>
          <Show when={state.error !== ''}>
            <Text style={{ fontSize: 13, color: theme().errorText }}>{state.error}</Text>
          </Show>
          <Show when={state.status !== ''}>
            <Text style={{ fontSize: 13, color: theme().muted }}>{state.status}</Text>
          </Show>
          <Show when={state.hasBot}>
            <Column style={{ gap: 16 }}>
            <Column style={{ gap: 0 }}>
              <Row style={{ gap: 8, alignItems: "center", padding: "0,0,8,0" }}>
                <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg }}>任务</Text>
                <Spacer />
                <Text style={{ fontSize: 12, color: theme().tertiary }}>
                  {state.tasks.length}
                   条
                </Text>
              </Row>
              <Divider style={{ color: theme().divider }} />
              <Show when={state.tasks.length === 0}>
                <Text style={{ fontSize: 13, color: theme().muted, padding: "10,0" }}>还没有定时任务。下面新建一条，或让机器人用 schedule_create 建。</Text>
              </Show>
              <Show when={state.tasks.length > 0}>
                <Column style={{ gap: 0 }}>
                <For each={state.tasks} key={(t) => t.id}>
                  {(t) => (
                    <Column style={{ gap: 0 }}>
                  <Row style={{ gap: 10, alignItems: "center", padding: "9,8", borderRadius: 6, hover: { background: theme().fillHover } }}>
                    <Text style={{ fontSize: 13, color: t.enabled ? theme().accentInk : theme().tertiary }}>●</Text>
                    <Column style={{ gap: 2, flexGrow: 1, flexBasis: 0, minWidth: 0 }}>
                      <Row style={{ gap: 6, alignItems: "center" }}>
                        <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg }}>{t.title}</Text>
                        <Show when={t.enabled}>
                          <Text style={{ fontSize: 12, color: theme().muted }}>启用</Text>
                        </Show>
                        <Show when={!t.enabled}>
                          <Text style={{ fontSize: 12, color: theme().tertiary }}>停用</Text>
                        </Show>
                        <Show when={t.cronBad}>
                          <Text style={{ fontSize: 12, color: theme().errorText }}>cron 非法</Text>
                        </Show>
                        <Show when={t.lastStatus === 'error'}>
                          <Text style={{ fontSize: 12, color: theme().errorText }}>上次失败</Text>
                        </Show>
                      </Row>
                      <Text style={{ fontSize: 12, singleLine: true, color: theme().muted }}>{meta(t)}</Text>
                    </Column>
                    <Row role="button" focusable label={'立即运行 ' + t.title} onClick={() => { run(t) }} style={{ padding: "4,6", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillSelected } }}><Text style={{ fontSize: 13, color: theme().accentInk }}>立即运行</Text></Row>
                    <Show when={t.enabled}>
                      <Row role="button" focusable label={'停用 ' + t.title} onClick={() => { toggle(t) }} style={{ padding: "4,6", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillSelected } }}><Text style={{ fontSize: 13, color: theme().accentInk }}>停用</Text></Row>
                    </Show>
                    <Show when={!t.enabled}>
                      <Row role="button" focusable label={'启用 ' + t.title} onClick={() => { toggle(t) }} style={{ padding: "4,6", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillSelected } }}><Text style={{ fontSize: 13, color: theme().accentInk }}>启用</Text></Row>
                    </Show>
                    <Row role="button" focusable label={'删除 ' + t.title} onClick={() => { remove(t) }} style={{ padding: "4,6", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillSelected } }}><Text style={{ fontSize: 13, color: theme().muted }}>删除</Text></Row>
                  </Row>
                  <Divider style={{ color: theme().divider }} />
                </Column>
                  )}
                </For>
              </Column>
              </Show>
            </Column>
            <Column style={{ gap: 10 }}>
              <Column style={{ gap: 0 }}>
                <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg, padding: "0,0,8,0" }}>新建任务</Text>
                <Divider style={{ color: theme().divider }} />
              </Column>
              <TextInput placeholder="任务名(可空，默认取内容前 40 字)" value={state.newTitle} onChange={(v) => { state.newTitle = v }} />
              <TextInput placeholder="0 9 * * *   (分 时 日 月 周；每天 9:00)" value={state.newCron} onChange={(v) => { state.newCron = v }} />
              <TextInput placeholder="到点要做什么，例如「总结今天的 GitHub 趋势」" value={state.newPrompt} onChange={(v) => { state.newPrompt = v }} />
              <Show when={state.formError !== ''}>
                <Text style={{ fontSize: 13, color: theme().errorText }}>{state.formError}</Text>
              </Show>
              <Row style={{ justifyContent: "end", alignItems: "center" }}><PrimaryButton onClick={add}>添加</PrimaryButton></Row>
            </Column>
          </Column>
          </Show>
        </Column>
      </ScrollView>
    </Column>
  )
}

