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
    confirmDeleteId: '',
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

  // 删除内联确认(与宿主批2口径一致):先武装「确认删除/取消」,
  // 15 秒过期自动收起,不叠弹窗、一击不落盘。
  let confirmTimer = null
  function armDelete(t) {
    state.confirmDeleteId = t.id
    if (confirmTimer !== null) clearTimeout(confirmTimer)
    confirmTimer = setTimeout(function () { state.confirmDeleteId = '' }, 15000)
  }
  function disarmDelete() {
    state.confirmDeleteId = ''
    if (confirmTimer !== null) { clearTimeout(confirmTimer); confirmTimer = null }
  }

  async function remove(t) {
    disarmDelete()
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
    disarmDelete()
    reload()
  })
  return (
    /* 定时任务整页(page.main):页头与返回栏由宿主画,这里只画内容。
    到点由这台电脑打开机器人在工作区里跑一轮;关掉窗口后不再触发。
    统一骨架:行式列表 + 发丝线,不套卡片。 */
    <Column class="w-full h-full gap-0">
      <ScrollView class="h-full grow min-h-0">
        <Column class="py-4 px-4 gap-4">
          <Row class="justify-between items-center gap-2">
            <Text class="text-[12px] truncate grow basis-0 min-w-0 text-tertiary">{state.pathText}</Text>
            <Button onClick={refresh}>刷新</Button>
          </Row>
          <Show when={state.error !== ''}>
            <Text class="text-[13px] text-error-text">{state.error}</Text>
          </Show>
          <Show when={state.status !== ''}>
            <Text class="text-[13px] text-muted">{state.status}</Text>
          </Show>
          <Show when={state.hasBot}>
            <Column class="gap-4">
            <Column class="gap-0">
              <Row class="gap-2 items-center pt-0 px-0 pb-2">
                <Text class="text-[13px] font-semibold text-fg">任务</Text>
                <Spacer />
                <Text class="text-[12px] text-tertiary">
                  {state.tasks.length}
                   条
                </Text>
              </Row>
              <Divider class="text-divider" />
              <Show when={state.tasks.length === 0}>
                <Text class="text-[13px] text-muted py-2.5 px-0">还没有定时任务。下面新建一条，或让机器人用 schedule_create 建。</Text>
              </Show>
              <Show when={state.tasks.length > 0}>
                <Column class="gap-0">
                <For each={state.tasks} key={(t) => t.id}>
                  {(t) => (
                    <Column class="gap-0">
                  <Row class="gap-2.5 items-center py-[9px] px-2 rounded-md hover:bg-fill-hover">
                    <Text class={() => "text-[13px]" + ((t.enabled) ? " text-accent-ink" : " text-tertiary")}>●</Text>
                    <Column class="gap-0.5 grow basis-0 min-w-0">
                      <Row class="gap-1.5 items-center">
                        <Text class="text-[13px] font-semibold text-fg">{t.title}</Text>
                        <Show when={t.enabled}>
                          <Text class="text-[12px] text-muted">启用</Text>
                        </Show>
                        <Show when={!t.enabled}>
                          <Text class="text-[12px] text-tertiary">停用</Text>
                        </Show>
                        <Show when={t.cronBad}>
                          <Text class="text-[13px] text-error-text">cron 非法</Text>
                        </Show>
                        <Show when={t.lastStatus === 'error'}>
                          <Text class="text-[13px] text-error-text">上次失败</Text>
                        </Show>
                      </Row>
                      <Text class="text-[12px] truncate text-muted">{meta(t)}</Text>
                    </Column>
                    <Row role="button" focusable label={'立即运行 ' + t.title} onClick={() => { run(t) }} class="py-1 px-1.5 rounded-md cursor-pointer hover:bg-fill-selected"><Text class="text-[13px] text-accent-ink">立即运行</Text></Row>
                    <Show when={t.enabled}>
                      <Row role="button" focusable label={'停用 ' + t.title} onClick={() => { toggle(t) }} class="py-1 px-1.5 rounded-md cursor-pointer hover:bg-fill-selected"><Text class="text-[13px] text-accent-ink">停用</Text></Row>
                    </Show>
                    <Show when={!t.enabled}>
                      <Row role="button" focusable label={'启用 ' + t.title} onClick={() => { toggle(t) }} class="py-1 px-1.5 rounded-md cursor-pointer hover:bg-fill-selected"><Text class="text-[13px] text-accent-ink">启用</Text></Row>
                    </Show>
                    <Show when={state.confirmDeleteId !== t.id}>
                      <Row role="button" focusable label={'删除 ' + t.title} onClick={() => { armDelete(t) }} class="py-1 px-1.5 rounded-md cursor-pointer hover:bg-fill-selected"><Text class="text-[13px] text-error-text">删除</Text></Row>
                    </Show>
                    <Show when={state.confirmDeleteId === t.id}>
                      <Row role="button" focusable label={'确认删除 ' + t.title} onClick={() => { remove(t) }} class="py-1 px-1.5 rounded-md cursor-pointer hover:bg-fill-selected"><Text class="text-[13px] font-semibold text-error-text">确认删除</Text></Row>
                      <Row role="button" focusable label="取消删除" onClick={disarmDelete} class="py-1 px-1.5 rounded-md cursor-pointer hover:bg-fill-selected"><Text class="text-[13px] text-muted">取消</Text></Row>
                    </Show>
                  </Row>
                  <Divider class="text-divider" />
                </Column>
                  )}
                </For>
              </Column>
              </Show>
            </Column>
            <Column class="gap-2.5">
              <Column class="gap-0">
                <Text class="text-[13px] font-semibold text-fg pt-0 px-0 pb-2">新建任务</Text>
                <Divider class="text-divider" />
              </Column>
              <Text class="text-[13px] font-semibold text-fg">任务名（可空）</Text>
              <TextInput label="任务名（可空）" placeholder="任务名(可空，默认取内容前 40 字)" value={state.newTitle} onChange={(v) => { state.newTitle = v }} />
              <Text class="text-[13px] font-semibold text-fg">定时规则（分 时 日 月 周）</Text>
              <TextInput label="定时规则（分 时 日 月 周）" placeholder="0 9 * * *   (分 时 日 月 周；每天 9:00)" value={state.newCron} onChange={(v) => { state.newCron = v }} />
              <Text class="text-[13px] font-semibold text-fg">到点要做什么</Text>
              <TextInput label="到点要做什么" placeholder="到点要做什么，例如「总结今天的 GitHub 趋势」" value={state.newPrompt} onChange={(v) => { state.newPrompt = v }} />
              <Show when={state.formError !== ''}>
                <Text class="text-[13px] text-error-text">{state.formError}</Text>
              </Show>
              <Row class="justify-end items-center"><PrimaryButton onClick={add}>添加</PrimaryButton></Row>
            </Column>
          </Column>
          </Show>
        </Column>
      </ScrollView>
    </Column>
  )
}

