// 宠物伙伴：对话区右上角的一只小宠。点击展开面板，可以选择宠物形象与机器人、
// 输入内容并发送到该机器人的普通会话；面板与收起态的气泡都会显示最近一句对话。
// 共享逻辑见 pet-shared.ts；本组件只管浮层的展开/收起与轮询启停。
import { reactive, onUnmount } from 'ada:surface'
import { createPetCore } from './pet-shared'

export default {
  name: 'PetBuddy',
  setup(props, ctx) {
    const core = createPetCore({ reactive, onUnmount }, ctx, {
      speech: '你好呀，点我聊聊天吧',
      speechClip: 26,
      msgClip: 180,
      chatLimit: 6,
      pollRequiresOpen: true,
    })
    const state = core.state

    function toggle() {
      state.open = !state.open
      if (state.open) {
        state.error = ''
        core.loadPetStyle()
        core.refreshBots()
        core.refreshChat()
        core.startPolling()
      } else {
        core.stopPolling()
      }
    }

    ctx.on('session', function () {
      if (state.open) core.refreshBots()
    })

    return Object.assign({}, core, { toggle })
  },
}

export const template = (
  <Column gap="0" align="start">
    <Column a-if={!state.open} gap="0">
      <Row a-on:click={toggle} role="button" focusable a-bind:label={collapsedLabel()}
           align="center" gap="6" padding="4,10,4,8" radius="14"
           border="1" a-bind:border-color={theme.border} a-bind:background={theme.elevated}
           a-bind:hover-background={theme.fillHover} cursor="pointer"
           shadow="2" shadow-y="1" shadow2="24" shadow2-y="8">
        <Image a-bind:src={state.petArt} width="20" height="20" fit="contain" />
        <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>小宠</Text>
        <Text font-size="12" single-line max-width="200" a-bind:color={theme.tertiary}>{state.speech}</Text>
      </Row>
    </Column>
    <Column a-if={state.open} width="288" max-width="100%" gap="8" padding="12" radius="14"
            border="1" a-bind:border-color={theme.border} a-bind:background={theme.elevated}
            shadow="2" shadow-y="1" shadow2="32" shadow2-y="12">
      <Row gap="8" align="center">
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
        <Button a-on:click={toggle}>收起</Button>
      </Row>
      <Divider a-bind:color={theme.divider} />
      <Text font-size="12" a-bind:color={theme.tertiary}>选择形象</Text>
      <Row gap="3" align="center">
        <Column a-for="p in pets" a-key={p.id} a-on:click={choosePet(p)} gap="2" align="center"
                role="button" focusable a-bind:label={petCardLabel(p)} a-bind:selected={state.petStyle === p.id}
                padding="4,4" radius="8" border="1" cursor="pointer"
                a-bind:border-color={petCardBorder(p.id)} a-bind:background={petCardBg(p.id)}>
          <Image a-bind:src={p.art} width="24" height="24" fit="contain" />
          <Text font-size="11" a-bind:color={petCardText(p.id)}>{p.name}</Text>
        </Column>
      </Row>
      <Text font-size="12" a-bind:color={theme.tertiary}>选一个机器人</Text>
      <Text a-if={state.loaded && state.bots.length === 0} font-size="12" a-bind:color={theme.tertiary}>还没有机器人，先在侧栏添加一个吧。</Text>
      <Scroll a-if={state.bots.length > 0} max-height="132" scroll-key="pet-buddy-bots">
        <Column gap="4">
          <Row a-for="b in state.bots" a-key={b.id} a-on:click={chooseBot(b)} gap="6" align="center"
               role="button" focusable a-bind:label={botRowLabel(b)} a-bind:selected={isPicked(b.id)}
               padding="7,8" radius="8" border="1" cursor="pointer"
               a-bind:background={botRowBg(b.id)} a-bind:border-color={botRowBorder(b.id)}>
            <Text font-size="12" font-weight="600" single-line grow basis="0" min-width="0"
                  a-bind:color={botRowColor(b.id)}>{botLabel(b)}</Text>
            <Text font-size="11" a-bind:color={theme.tertiary}>{stateLabel(b.state)}</Text>
          </Row>
        </Column>
      </Scroll>
      <Divider a-bind:color={theme.divider} />
      <Column a-if={state.messages.length > 0} gap="4">
        <Scroll max-height="120" scroll-key="pet-buddy-messages" follow-end>
          <Column gap="6">
            <Column a-for="m in state.messages" a-key={m.id} gap="2" padding="6,8" radius="8"
                    a-bind:background={msgBg(m.role)}>
              <Row gap="6" align="center">
                <Text font-size="11" a-bind:color={theme.tertiary}>{roleLabel(m)}</Text>
                <Spacer />
                <Text a-if={messageOrigin(m) !== ''} font-size="11" single-line max-width="120"
                      a-bind:color={theme.tertiary}>{messageOrigin(m)}</Text>
              </Row>
              <Markdown text={msgSource(m)} font-size="13" />
            </Column>
          </Column>
        </Scroll>
      </Column>
      <Text a-if={state.messages.length === 0 && state.selectedId > 0} font-size="12" a-bind:color={theme.tertiary}>还没有对话，和「{state.selectedName}」打个招呼吧～</Text>
      <Row gap="6" align="center">
        <TextInput a-model={state.draft} placeholder="对小宠说点什么…" grow a-on:submit={send} />
        <PrimaryButton a-on:click={send}>发送</PrimaryButton>
      </Row>
      <Text a-if={state.error !== ''} font-size="12" a-bind:color={theme.errorText}>{state.error}</Text>
    </Column>
  </Column>
)
