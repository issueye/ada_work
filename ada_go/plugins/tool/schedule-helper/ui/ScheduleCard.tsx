import { reactive } from 'ada:surface'

export default {
  name: 'ScheduleCard',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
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

    function reload() {
      apply(ctx.api.call('host', 'schedule.get'))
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

    function add() {
      state.formError = ''
      if (state.newPrompt.trim() === '') {
        state.formError = '内容不能为空'
        return
      }
      try {
        apply(ctx.api.call('host', 'schedule.add', {
          title: state.newTitle.trim(),
          cron: state.newCron.trim(),
          prompt: state.newPrompt.trim(),
        }))
        state.newTitle = ''
        state.newCron = ''
        state.newPrompt = ''
        state.status = ''
        ctx.toast('已添加定时任务')
      } catch (e) {
        // 校验失败(cron 非法、超过上限)由 App 给出原因,直接显示在表单里。
        state.formError = String(e)
      }
    }

    function remove(t) {
      try {
        apply(ctx.api.call('host', 'schedule.delete', t.id))
        ctx.toast('定时任务已删除')
      } catch (e) {
        state.status = '删除失败: ' + String(e)
      }
    }

    function toggle(t) {
      try {
        const r = ctx.api.call('host', 'schedule.toggle', t.id)
        // 只改这一行:整表重读会把用户正在填的新建表单状态冲掉。
        for (const x of state.tasks) {
          if (x.id === r.id) x.enabled = !!r.enabled
        }
        reload()
      } catch (e) {
        state.status = '启停失败: ' + String(e)
      }
    }

    function run(t) {
      try {
        apply(ctx.api.call('host', 'schedule.run', t.id))
        ctx.toast('已触发一轮')
      } catch (e) {
        state.status = '没有跑起来: ' + String(e)
      }
    }

    reload()
    ctx.on('session', reload)
    // 整页(page.main)由宿主统一开关与返回;每次进入或会话切换都重新读取清单。
    ctx.on('open', function () {
      state.status = ''
      state.formError = ''
      reload()
    })
    return { state, theme, refresh, add, remove, toggle, run, meta }
  },
}

export const template = (
/* 定时任务整页(page.main):页头与返回栏由宿主画,这里只画内容。
       到点由这台电脑打开机器人在工作区里跑一轮;关掉窗口后不再触发。
       统一骨架:行式列表 + 发丝线,不套卡片。 */
  <Column fill gap="0">
    <Scroll fill-y grow min-height="0">
      <Column padding="16,24" gap="16">
        <Row justify="space-between" align="center" gap="8">
          <Text font-size="12" single-line grow basis="0" min-width="0" a-bind:color={theme.tertiary}>{state.pathText}</Text>
          <Button a-on:click={refresh}>刷新</Button>
        </Row>
        <Text a-if={state.error !== ''} font-size="13" a-bind:color={theme.errorText}>{state.error}</Text>
        <Text a-if={state.status !== ''} font-size="13" a-bind:color={theme.muted}>{state.status}</Text>

        <Column a-if={state.hasBot} gap="16">
          <Column gap="0">
            <Row gap="8" align="center" padding="0,0,8,0">
              <Text font-size="13" font-weight="600" a-bind:color={theme.fg}>任务</Text>
              <Spacer />
              <Text font-size="12" a-bind:color={theme.tertiary}>{state.tasks.length} 条</Text>
            </Row>
            <Divider a-bind:color={theme.divider} />
            <Text a-if={state.tasks.length === 0} font-size="13" a-bind:color={theme.muted} padding="10,0">还没有定时任务。下面新建一条，或让机器人用 schedule_create 建。</Text>
            <Column a-if={state.tasks.length > 0} gap="0">
              <Column a-for="t in state.tasks" a-key={t.id} gap="0"
                      transition="150" transition-ease="out" enter exit>
                <Row gap="10" align="center" padding="9,8" radius="6"
                     a-bind:hover-background={theme.fillHover}>
                  <Text font-size="13" a-bind:color={t.enabled ? theme.accentInk : theme.tertiary}>●</Text>
                  <Column gap="2" grow basis="0" min-width="0">
                    <Row gap="6" align="center">
                      <Text font-size="13" font-weight="600" a-bind:color={theme.fg}>{t.title}</Text>
                      <Text a-if={t.enabled} font-size="12" a-bind:color={theme.muted}>启用</Text>
                      <Text a-if={!t.enabled} font-size="12" a-bind:color={theme.tertiary}>停用</Text>
                      <Text a-if={t.cronBad} font-size="12" a-bind:color={theme.errorText}>cron 非法</Text>
                      <Text a-if={t.lastStatus === 'error'} font-size="12" a-bind:color={theme.errorText}>上次失败</Text>
                    </Row>
                    <Text font-size="12" single-line a-bind:color={theme.muted}>{meta(t)}</Text>
                  </Column>
                  <Row a-on:click={run(t)} role="button" focusable a-bind:label={'立即运行 ' + t.title} padding="4,6" radius="6" cursor="pointer"
                       a-bind:hover-background={theme.fillSelected}>
                    <Text font-size="13" a-bind:color={theme.accentInk}>立即运行</Text>
                  </Row>
                  <Row a-if={t.enabled} a-on:click={toggle(t)} role="button" focusable a-bind:label={'停用 ' + t.title} padding="4,6" radius="6" cursor="pointer"
                       a-bind:hover-background={theme.fillSelected}>
                    <Text font-size="13" a-bind:color={theme.accentInk}>停用</Text>
                  </Row>
                  <Row a-if={!t.enabled} a-on:click={toggle(t)} role="button" focusable a-bind:label={'启用 ' + t.title} padding="4,6" radius="6" cursor="pointer"
                       a-bind:hover-background={theme.fillSelected}>
                    <Text font-size="13" a-bind:color={theme.accentInk}>启用</Text>
                  </Row>
                  <Row a-on:click={remove(t)} role="button" focusable a-bind:label={'删除 ' + t.title} padding="4,6" radius="6" cursor="pointer"
                       a-bind:hover-background={theme.fillSelected}>
                    <Text font-size="13" a-bind:color={theme.muted}>删除</Text>
                  </Row>
                </Row>
                <Divider a-bind:color={theme.divider} />
              </Column>
            </Column>
          </Column>

          <Column gap="10">
            <Column gap="0">
              <Text font-size="13" font-weight="600" a-bind:color={theme.fg} padding="0,0,8,0">新建任务</Text>
              <Divider a-bind:color={theme.divider} />
            </Column>
            <TextInput a-model={state.newTitle} placeholder="任务名(可空，默认取内容前 40 字)" />
            <TextInput a-model={state.newCron} placeholder="0 9 * * *   (分 时 日 月 周；每天 9:00)" />
            <TextInput a-model={state.newPrompt} placeholder="到点要做什么，例如「总结今天的 GitHub 趋势」" />
            <Text a-if={state.formError !== ''} font-size="13" a-bind:color={theme.errorText}>{state.formError}</Text>
            <Row justify="end" align="center">
              <PrimaryButton a-on:click={add}>添加</PrimaryButton>
            </Row>
          </Column>
        </Column>
      </Column>
    </Scroll>
  </Column>
)
