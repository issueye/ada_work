// ada-ui-exempt: pet 圆润外观单列豁免(设计稿 v2)——外层浮卡/收缩药丸
// 圆角 14 与轻阴影保留,内层行/气泡已收圆角 6;ada check 据此放行
// 本文件的 rounded-[>6px]/shadow,其余纪律(字号/语义色/role)不豁免。
import { Button, Column, Divider, For, Icon, Image, Markdown, Popover, PrimaryButton, Row, ScrollView, Show, Spacer, Text, TextInput } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"
import { createPetCore } from './pet-shared'

export default function PetDesktop(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const core = createPetCore(theme, {
    speech: '我在桌面上陪你呀',
    speechClip: 40,
    msgClip: 800,
    chatLimit: 20,
    guardPolling: true,
    pollAfterSendAlways: true,
    extraState: { petMenuOpen: false },
    onChoosePet: function () { core.state.petMenuOpen = false },
  })
  const state = core.state
  const { pets, choosePet, chooseBot, isPicked, petCardBg, petCardBorder, petCardText, petCardLabel, botRowLabel, botRowBg, botRowColor, botRowBorder, collapsedLabel, messageOrigin, stateLabel, botLabel, msgBg, roleLabel, msgSource, send } = core

  function onPetMenu(e) {
    state.petMenuOpen = !!(e && e.open)
  }

  function selectedBot() {
    for (let i = 0; i < state.bots.length; i++) {
      if (state.bots[i].id === state.selectedId) return state.bots[i]
    }
    return null
  }

  function selectedStateLabel() {
    const b = selectedBot()
    return b ? core.stateLabel(b.state) : ''
  }

  function selectedHint() {
    if (!state.selectedId) return '在左侧选择机器人开始对话'
    return '查看该机器人所有会话的最近消息'
  }

  function petMenuLabel() {
    return '选择形象，当前' + state.petName
  }

  async function setPanel(open) {
    try {
      await host.dispatch("host.window.setPetPanel", { open: open })
    } catch (e) {
      // 尺寸切换失败回滚展开态:面板与窗口尺寸不脱节
      // (展开失败不被小窗裁、收起失败不留大透明窗)。
      state.open = !open
      state.error = core.errorText(e)
    }
  }

  function openPanel() {
    state.open = true
    state.error = ''
    setPanel(true)
    core.loadPetStyle()
    core.refreshBots()
    core.refreshChat()
    core.startPolling()
  }

  function closePanel() {
    state.open = false
    state.error = ''
    setPanel(false)
  }

  async function restoreMain() {
    try {
      await host.dispatch("host.window.showMain")
    } catch (e) {
      state.error = core.errorText(e)
    }
  }

  // 宿主显示桌面宠物窗口时发 open：刷新形象/列表/消息并开始轮询。
  function onShow() {
    core.loadPetStyle()
    core.refreshBots()
    core.refreshChat()
    core.startPolling()
  }

  // 宠物窗口隐藏（如 window.pet 槽位停用）时宿主发 window.close：停表，避免后台空转。
  function onHide() {
    core.stopPolling()
    // 停用/隐藏后展开态归零:宿主同步把窗口尺寸重置为收起,
    // 再启用时药丸与窗口一致,不出现大透明窗装小药丸。
    state.open = false
  }

  onEvent("plugin.pet-buddy.open", onShow)
  onEvent("plugin.pet-buddy.window.close", onHide)

  return (
    <Column dragWindow class="gap-0 items-center justify-center">
      <Show when={!state.open}>
        <Row class="gap-3 items-end py-2 px-2.5">
        <Column class="items-center gap-1">
          <Row class="w-[88px] h-[88px] rounded-[44px] items-center justify-center border border-border bg-elevated" style={{ shadow: { y: 2, blur: 2, color: "rgba(0,0,0,0.18)" } }}><Image src={state.petArt} fit="contain" class="w-[72px] h-[72px]" /></Row>
          <Row role="button" focusable label="点我聊天" onClick={openPanel} class="cursor-pointer py-[7px] px-2"><Text class="text-[12px] text-tertiary">点我聊天</Text></Row>
          <Text class="text-[12px] text-tertiary">可拖动我移动位置</Text>
        </Column>
        <Column role="button" focusable label={collapsedLabel()} onClick={openPanel} class="cursor-pointer gap-1 py-2.5 px-3 rounded-[14px] max-w-[208px] border border-border bg-elevated" style={{ shadow: { y: 1, blur: 2, color: "rgba(0,0,0,0.18)" } }}>
          <Row class="gap-1.5 items-center">
            <Text class="text-[12px] font-semibold text-fg">小宠</Text>
            <Text class="text-[12px] text-tertiary">{state.petName}</Text>
            <Text class="text-[12px] text-tertiary">桌面上陪你</Text>
          </Row>
          <Text class="text-[12px] leading-[1.45] text-fg" style={{ maxLines: 3 }}>{state.speech}</Text>
          <Text class="text-[12px] text-accent-ink">点我和机器人聊天</Text>
        </Column>
      </Row>
      </Show>
      <Show when={state.open}>
        <Column class="w-[636px] h-[456px] gap-0 p-0 rounded-[14px] border border-border bg-elevated" style={{ shadow: { y: 1, blur: 2, color: "rgba(0,0,0,0.18)" } }}>
        <Row class="gap-2.5 items-center pt-3 px-3.5 pb-2.5">
          <Row class="w-[30px] h-[30px] rounded-md items-center justify-center bg-fill-selected"><Image src={state.petArt} fit="contain" class="w-[24px] h-[24px]" /></Row>
          <Column class="gap-px grow basis-0 min-w-0">
            <Row class="gap-1.5 items-center">
              <Text class="text-[13px] font-semibold text-fg">小宠</Text>
              <Text class="text-[12px] text-tertiary">{state.petName}</Text>
            </Row>
            <Text tooltip={state.speech} class="text-[12px] truncate text-tertiary">{state.speech}</Text>
          </Column>
          <Popover open={state.petMenuOpen} placement="bottom" onChange={onPetMenu}>
            <Row role="button" focusable label={petMenuLabel()} expanded={state.petMenuOpen} class="gap-1 items-center py-1 px-2 rounded-md border cursor-pointer border-border bg-bg hover:bg-elevated">
              <Image src={state.petArt} fit="contain" class="w-[18px] h-[18px]" />
              <Text class="text-[12px] text-fg">选择形象</Text>
              <Text class="text-[12px] text-tertiary">{state.petName}</Text>
              <Icon name="chevron-down" class="text-[12px] text-tertiary" />
            </Row>
            <Column class="w-[152px] gap-0.5 p-1.5">
              <For each={pets} key={(p) => p.id}>
                {(p) => (
                  <Row role="button" focusable disabled={state.choosingPet} label={petCardLabel(p)} selected={state.petStyle === p.id} onClick={() => { choosePet(p) }} class="gap-1.5 items-center py-1.5 px-2 min-h-[28px] rounded-md border cursor-pointer" style={{ borderColor: petCardBorder(p.id), background: petCardBg(p.id) }}>
                <Image src={p.art} fit="contain" class="w-[22px] h-[22px]" />
                <Text class="text-[12px]" style={{ color: petCardText(p.id) }}>{p.name}</Text>
              </Row>
                )}
              </For>
            </Column>
          </Popover>
          <Button onClick={restoreMain}>主窗</Button>
          <Button onClick={closePanel}>收起</Button>
        </Row>
        <Divider class="text-divider" />
        <Row class="grow basis-0 min-h-0 gap-0 items-stretch">
          <Column class="w-[194px] min-h-0 gap-2 py-2.5 px-3 bg-bg">
            <Text class="text-[12px] font-semibold text-tertiary">选一个机器人</Text>
            <ScrollView class="grow min-h-0">
              <Column class="gap-1">
                <For each={state.bots} key={(b) => b.id}>
                  {(b) => (
                    <Row role="button" focusable label={botRowLabel(b)} selected={isPicked(b.id)} onClick={() => { chooseBot(b) }} class={() => "gap-1.5 items-center py-1.5 px-2 rounded-md cursor-pointer border" + ((isPicked(b.id)) ? " border-accent" : " border-border")} style={{ background: botRowBg(b.id) }}>
                  <Column class="gap-0.5 grow basis-0 min-w-0">
                    <Text tooltip={botLabel(b)} class="text-[12px] font-semibold truncate" style={{ color: botRowColor(b.id) }}>{botLabel(b)}</Text>
                    <Text class="text-[12px] text-tertiary">{stateLabel(b.state)}</Text>
                  </Column>
                </Row>
                  )}
                </For>
                <Show when={!state.loaded}>
                  <Text class="text-[12px] text-tertiary p-1">正在读取机器人…</Text>
                </Show>
                <Show when={state.loaded && state.bots.length === 0}>
                  <Text class="text-[12px] text-tertiary p-1">还没有机器人，先回到主窗添加。</Text>
                </Show>
              </Column>
            </ScrollView>
          </Column>
          <Column class="grow basis-0 min-w-0 min-h-0 gap-0">
            <Row class="gap-2 items-center pt-[9px] px-3 pb-2">
              <Column class="gap-px grow basis-0 min-w-0">
                <Text tooltip={state.selectedName || '未选择机器人'} class="text-[14px] font-semibold truncate text-fg">{state.selectedName || '未选择机器人'}</Text>
                <Text tooltip={selectedHint()} class="text-[12px] truncate text-tertiary">{selectedHint()}</Text>
              </Column>
              <Show when={state.selectedId > 0}>
                <Text class="text-[12px] text-accent-ink">{selectedStateLabel()}</Text>
              </Show>
            </Row>
            <Divider class="text-divider" />
            <ScrollView scrollKey="pet-chat-messages" followEnd class="grow min-h-0">
              <Column class="py-2.5 px-3 gap-2">
                <For each={state.messages} key={(m) => m.id}>
                  {(m) => (
                    <Column class="gap-[3px] py-2 px-2.5 rounded-md border border-border" style={{ background: msgBg(m.role) }}>
                  <Row class="gap-1.5 items-center">
                    <Text class="text-[12px] text-tertiary">{roleLabel(m)}</Text>
                    <Spacer />
                    <Show when={messageOrigin(m) !== ''}>
                      <Text tooltip={messageOrigin(m)} class="text-[12px] truncate max-w-[240px] text-tertiary">{messageOrigin(m)}</Text>
                    </Show>
                  </Row>
                  {/* Markdown 主题字号由宿主读 style.fontSize,类名通道未接此处,保留对象式 */}
                  <Markdown text={msgSource(m)} style={{ fontSize: 13 }} />
                </Column>
                  )}
                </For>
                <Show when={state.messages.length === 0 && state.selectedId > 0}>
                  <Column class="gap-1 py-[18px] px-2 items-center">
                  <Text class="text-[12px] text-tertiary">还没有对话</Text>
                  <Text class="text-[12px] text-tertiary">
                    和「
                    {state.selectedName}
                    」打个招呼吧～
                  </Text>
                </Column>
                </Show>
                <Show when={state.messages.length === 0 && state.selectedId === 0}>
                  <Text class="text-[12px] text-tertiary py-[18px] px-2">在左侧选择一个机器人开始对话。</Text>
                </Show>
              </Column>
            </ScrollView>
            <Divider class="text-divider" />
            <Column class="gap-[5px] py-2.5 px-3">
              <Row class="gap-1.5 items-center">
                <TextInput label="对小宠说点什么" placeholder="对小宠说点什么…" disabled={state.sending || !state.loaded} value={state.draft} onChange={(v) => { state.draft = v }} onSubmit={send} class="grow" />
                <PrimaryButton disabled={state.sending || !state.loaded || state.selectedId === 0} onClick={send}>{state.sending ? '发送中…' : '发送'}</PrimaryButton>
              </Row>
              <Show when={state.error !== ''}>
                <Text class="text-[12px] text-error-text">{state.error}</Text>
              </Show>
              <Text class="text-[12px] text-tertiary">精简对话 · 覆盖该机器人所有会话的最近消息</Text>
            </Column>
          </Column>
        </Row>
      </Column>
      </Show>
    </Column>
  )
}

