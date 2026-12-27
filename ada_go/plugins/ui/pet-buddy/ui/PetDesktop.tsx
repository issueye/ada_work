// 桌面宠物：应用启动后，由宿主画进独立透明置顶窗口（window.pet 槽位）。
// 收起态是一只宠物头像 + 最近一句对话气泡；点击后展开精简面板，可切换形象、
// 选择机器人、输入内容并查看最近 20 条对话，也可点「主窗」还原 A哒 主窗口。
// 共享逻辑见 pet-shared.ts；本组件只管窗口显隐、面板缩放与还原主窗。
import { reactive, onUnmount } from 'ada:surface'
import { createPetCore } from './pet-shared'

export default {
  name: 'PetDesktop',
  setup(props, ctx) {
    const core = createPetCore({ reactive, onUnmount }, ctx, {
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

    function setPanel(open) {
      try {
        ctx.api.call('host', 'window.setPetPanel', { open: open })
      } catch (e) {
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

    function restoreMain() {
      try {
        ctx.api.call('host', 'window.showMain')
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
    }

    ctx.on('open', onShow)
    ctx.on('window.close', onHide)

    return Object.assign({}, core, {
      openPanel, closePanel, restoreMain, onPetMenu,
      petMenuLabel, selectedStateLabel, selectedHint,
    })
  },
}

export const template = (
  <Column gap="0" align="center" justify="center" drag-window>
    <Row a-if={!state.open} gap="12" align="end" padding="8,10">
      <Column align="center" gap="4">
        <Row width="88" height="88" radius="44" align="center" justify="center"
             border="1" a-bind:border-color={theme.border} a-bind:background={theme.elevated}
             shadow="2" shadow-y="2" shadow2="18" shadow2-y="6">
          <Image a-bind:src={state.petArt} width="72" height="72" fit="contain" />
        </Row>
        <Row a-on:click={openPanel} role="button" focusable label="点我聊天" cursor="pointer" padding="7,8">
          <Text font-size="11" a-bind:color={theme.tertiary}>点我聊天</Text>
        </Row>
        <Text font-size="10" a-bind:color={theme.tertiary}>可拖动我移动位置</Text>
      </Column>
      <Column a-on:click={openPanel} role="button" focusable a-bind:label={collapsedLabel()} cursor="pointer" gap="4" padding="10,12" radius="14" max-width="208"
              border="1" a-bind:border-color={theme.border} a-bind:background={theme.elevated}
              shadow="2" shadow-y="1" shadow2="24" shadow2-y="8">
        <Row gap="6" align="center">
          <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>小宠</Text>
          <Text font-size="11" a-bind:color={theme.tertiary}>{state.petName}</Text>
          <Text font-size="11" a-bind:color={theme.tertiary}>桌面上陪你</Text>
        </Row>
        <Text font-size="12" line-height="1.45" max-lines="3" a-bind:color={theme.fg}>{state.speech}</Text>
        <Text font-size="11" a-bind:color={theme.accentInk}>点我和机器人聊天</Text>
      </Column>
    </Row>
    <Column a-if={state.open} width="636" height="456" gap="0" padding="0" radius="14"
            border="1" a-bind:border-color={theme.border} a-bind:background={theme.elevated}
            shadow="2" shadow-y="1" shadow2="32" shadow2-y="12">
      <Row gap="10" align="center" padding="12,14,10,14">
        <Row width="30" height="30" radius="10" align="center" justify="center"
             a-bind:background={theme.accentBg}>
          <Image a-bind:src={state.petArt} width="24" height="24" fit="contain" />
        </Row>
        <Column gap="1" grow basis="0" min-width="0">
          <Row gap="6" align="center">
            <Text font-size="13" font-weight="600" a-bind:color={theme.fg}>小宠</Text>
            <Text font-size="11" a-bind:color={theme.tertiary}>{state.petName}</Text>
          </Row>
          <Text font-size="11" single-line a-bind:color={theme.tertiary}>{state.speech}</Text>
        </Column>
        <Popover a-bind:open={state.petMenuOpen} placement="bottom" a-on:change={onPetMenu}>
          <Row role="button" focusable a-bind:label={petMenuLabel()} a-bind:expanded={state.petMenuOpen}
               gap="4" align="center" padding="4,8" radius="8" border="1" cursor="pointer"
               a-bind:border-color={theme.border} a-bind:background={theme.bg}
               a-bind:hover-background={theme.elevated}>
            <Image a-bind:src={state.petArt} width="18" height="18" fit="contain" />
            <Text font-size="11" a-bind:color={theme.fg}>选择形象</Text>
            <Text font-size="11" a-bind:color={theme.tertiary}>{state.petName}</Text>
            <Icon name="chevron-down" font-size="11" a-bind:color={theme.tertiary} />
          </Row>
          <Column width="152" gap="2" padding="6">
            <Row a-for="p in pets" a-key={p.id} a-on:click={choosePet(p)} gap="6" align="center"
                 role="button" focusable a-bind:label={petCardLabel(p)} a-bind:selected={state.petStyle === p.id}
                 padding="4,6" radius="8" border="1" cursor="pointer"
                 a-bind:border-color={petCardBorder(p.id)} a-bind:background={petCardBg(p.id)}>
              <Image a-bind:src={p.art} width="22" height="22" fit="contain" />
              <Text font-size="11" a-bind:color={petCardText(p.id)}>{p.name}</Text>
            </Row>
          </Column>
        </Popover>
        <Button a-on:click={restoreMain}>主窗</Button>
        <Button a-on:click={closePanel}>收起</Button>
      </Row>
      <Divider a-bind:color={theme.divider} />
      <Row grow basis="0" min-height="0" gap="0" align="stretch">
        <Column width="194" min-height="0" gap="8" padding="10,12,10,12" a-bind:background={theme.bg}>
          <Text font-size="11" font-weight="600" a-bind:color={theme.tertiary}>选一个机器人</Text>
          <Scroll grow min-height="0">
            <Column gap="4">
              <Row a-for="b in state.bots" a-key={b.id} a-on:click={chooseBot(b)} gap="6" align="center"
                   role="button" focusable a-bind:label={botRowLabel(b)} a-bind:selected={isPicked(b.id)}
                   padding="6,8" radius="8" cursor="pointer" border="1"
                   a-bind:border-color={isPicked(b.id) ? theme.accent : theme.border}
                   a-bind:background={botRowBg(b.id)}>
                <Column gap="2" grow basis="0" min-width="0">
                  <Text font-size="12" font-weight="600" single-line
                        a-bind:color={botRowColor(b.id)}>{botLabel(b)}</Text>
                  <Text font-size="11" a-bind:color={theme.tertiary}>{stateLabel(b.state)}</Text>
                </Column>
              </Row>
              <Text a-if={state.loaded && state.bots.length === 0} font-size="11"
                    a-bind:color={theme.tertiary} padding="4">还没有机器人，先回到主窗添加。</Text>
            </Column>
          </Scroll>
        </Column>
        <Column grow basis="0" min-width="0" min-height="0" gap="0">
          <Row gap="8" align="center" padding="9,12,8,12">
            <Column gap="1" grow basis="0" min-width="0">
              <Text font-size="14" font-weight="600" single-line a-bind:color={theme.fg}>{state.selectedName || '未选择机器人'}</Text>
              <Text font-size="11" single-line a-bind:color={theme.tertiary}>{selectedHint()}</Text>
            </Column>
            <Text a-if={state.selectedId > 0} font-size="11" a-bind:color={theme.accentInk}>{selectedStateLabel()}</Text>
          </Row>
          <Divider a-bind:color={theme.divider} />
          <Scroll grow min-height="0" scroll-key="pet-chat-messages" follow-end>
            <Column padding="10,12" gap="8">
              <Column a-for="m in state.messages" a-key={m.id} gap="3" padding="8,10" radius="10"
                      border="1" a-bind:border-color={theme.border} a-bind:background={msgBg(m.role)}>
                <Row gap="6" align="center">
                  <Text font-size="11" a-bind:color={theme.tertiary}>{roleLabel(m)}</Text>
                  <Spacer />
                  <Text a-if={messageOrigin(m) !== ''} font-size="11" single-line max-width="240"
                        a-bind:color={theme.tertiary}>{messageOrigin(m)}</Text>
                </Row>
                <Markdown text={msgSource(m)} font-size="13" />
              </Column>
              <Column a-if={state.messages.length === 0 && state.selectedId > 0} gap="4" padding="18,8" align="center">
                <Text font-size="12" a-bind:color={theme.tertiary}>还没有对话</Text>
                <Text font-size="12" a-bind:color={theme.tertiary}>和「{state.selectedName}」打个招呼吧～</Text>
              </Column>
              <Text a-if={state.messages.length === 0 && state.selectedId === 0} font-size="12"
                    a-bind:color={theme.tertiary} padding="18,8">在左侧选择一个机器人开始对话。</Text>
            </Column>
          </Scroll>
          <Divider a-bind:color={theme.divider} />
          <Column gap="5" padding="10,12,10,12">
            <Row gap="6" align="center">
              <TextInput a-model={state.draft} placeholder="对小宠说点什么…" grow a-on:submit={send} />
              <PrimaryButton a-on:click={send}>发送</PrimaryButton>
            </Row>
            <Text a-if={state.error !== ''} font-size="12" a-bind:color={theme.errorText}>{state.error}</Text>
            <Text font-size="11" a-bind:color={theme.tertiary}>精简对话 · 覆盖该机器人所有会话的最近消息</Text>
          </Column>
        </Column>
      </Row>
    </Column>
  </Column>
)
