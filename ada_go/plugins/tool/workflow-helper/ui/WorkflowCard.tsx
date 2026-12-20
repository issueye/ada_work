import { reactive } from 'ada:surface'

const STATUS_OK = '#067647'
const STATUS_FAIL = '#B93B12'
const STATUS_SKIP = '#6E6E6E'
const DOT_IDLE = '#D9D9D9'
const IDLE_TEXT = '#6E6E6E'

export default {
  name: 'WorkflowCard',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    const state = reactive({
      open: false,
      flows: [],
      sel: '',
      steps: [],
      name: '',
      desc: '',
      selStep: -1,
      editID: '',
      editBot: '',
      editTask: '',
      status: '',
      error: '',
      hint: '',
      hintColor: IDLE_TEXT,
      confirmDel: false,
    })

    function flowOf(name) {
      for (const f of state.flows) if (f.name === name) return f
      return null
    }

    // shortPath 只留末尾两段:标题栏放不下整条绝对路径,用户只关心「哪个工作区」。
    function shortPath(p) {
      const parts = String(p || '').split(/[\\/]/)
      if (parts.length <= 2) return p
      return '…/' + parts.slice(-2).join('/')
    }

    function statusOf(f, id) {
      if (!f || !f.run) return ''
      if (f.run.failed === id) return '失败'
      if ((f.run.skippedIds || []).indexOf(id) >= 0) return '跳过'
      if ((f.run.completedIds || []).indexOf(id) >= 0) return '完成'
      return ''
    }

    function statusColorOf(f, id) {
      const st = statusOf(f, id)
      if (st === '失败') return theme.errorText || STATUS_FAIL
      if (st === '跳过') return theme.tertiary || STATUS_SKIP
      if (st === '完成') return theme.successText || STATUS_OK
      return DOT_IDLE
    }

    // loadDraft 取一条编排的步骤原始 JSON,叠上面板的编辑状态。
    function loadDraft(name) {
      const f = flowOf(name)
      state.sel = name
      state.name = name
      state.desc = f ? f.description : ''
      state.selStep = -1
      state.status = ''
      state.confirmDel = false
      const steps = f && Array.isArray(f.steps) ? f.steps : []
      state.steps = steps.map((s, i) => ({
        i: i,
        key: name + '/step/' + i,
        id: s.id,
        bot: String((s.raw && s.raw.bot) || ''),
        task: String((s.raw && s.raw.task) || ''),
        raw: s.raw || {},
        status: statusOf(f, s.id),
        statusColor: statusColorOf(f, s.id),
        dot: '●',
      }))
    }

    function apply(info) {
      if (!info) {
        state.error = '宿主没有返回编排列表'
        return
      }
      state.flows = info.workflows || []
      state.error = info.error || ''
      state.hint = info.hasBot ? shortPath(info.dir) : '先选择一个会话'
      state.hintColor = info.hasBot ? (theme.tertiary || IDLE_TEXT) : (theme.errorText || STATUS_FAIL)
      if (state.sel === '' && state.flows.length > 0) loadDraft(state.flows[0].name)
    }

    function reload() {
      apply(ctx.api.call('host', 'workflow.get'))
    }

    function pick(name) {
      loadDraft(name)
    }

    function makeStep(i) {
      const id = 's' + String(i + 1)
      return { i: i, key: state.sel + '/step/' + i, id: id, bot: '', task: '',
               raw: { id: id, bot: '', task: '' }, status: '', statusColor: DOT_IDLE, dot: '●' }
    }

    // reindex 只重排序号与 key:顺序变了要让模板按新顺序重画节点。
    function reindex() {
      for (let i = 0; i < state.steps.length; i++) {
        state.steps[i].i = i
        state.steps[i].key = state.sel + '/step/' + String(i)
      }
    }

    function newFlow() {
      const name = 'plan-' + String(state.flows.length + 1)
      state.sel = name
      state.name = name
      state.desc = ''
      state.selStep = -1
      state.confirmDel = false
      state.status = '还没有保存:填好成员与任务再点「保存」'
      state.steps = [makeStep(0)]
      reindex()
    }

    function addStep() {
      const used = {}
      for (const s of state.steps) used[s.id] = true
      let n = state.steps.length + 1
      while (used['s' + String(n)]) n += 1
      const step = makeStep(state.steps.length)
      step.id = 's' + String(n)
      step.raw.id = step.id
      state.steps.push(step)
      state.status = '加了 ' + step.id + ',记得点「保存」'
      reindex()
    }

    function pickStep(i) {
      state.selStep = i
      const s = state.steps[i]
      state.editID = s.id
      state.editBot = s.bot
      state.editTask = s.task
    }

    function applyEdits() {
      if (state.selStep < 0) return
      const s = state.steps[state.selStep]
      const id = state.editID.trim()
      const bot = state.editBot.trim()
      const task = state.editTask.trim()
      if (id === '') {
        state.status = '步骤 id 不能为空'
        return
      }
      if (bot === '') {
        state.status = '要写派给哪个成员(id 或唯一名字)'
        return
      }
      if (task === '') {
        state.status = '任务说明不能为空:写目标 / 范围 / 验收'
        return
      }
      for (const other of state.steps) {
        if (other !== s && other.id === id) {
          state.status = '步骤 id 重复: ' + id
          return
        }
      }
      s.id = id
      s.bot = bot
      s.task = task
      s.raw.id = id
      s.raw.bot = bot
      s.raw.task = task
      s.key = state.sel + '/step/' + String(state.selStep)
      state.status = '已改 ' + id + ',记得点「保存」'
    }

    function move(delta) {
      if (state.selStep < 0) return
      const to = state.selStep + delta
      if (to < 0 || to >= state.steps.length) return
      const a = state.steps[state.selStep]
      state.steps[state.selStep] = state.steps[to]
      state.steps[to] = a
      state.selStep = to
      state.status = '顺序改了,保存后生效'
      reindex()
    }

    function removeStep() {
      if (state.selStep < 0) return
      state.steps.splice(state.selStep, 1)
      state.selStep = -1
      state.status = '删了一步,保存后生效'
      reindex()
    }

    // clean 只留定义文件要的字段:展示字段一律剥掉。
    function clean() {
      const out = []
      for (const s of state.steps) {
        const raw = Object.assign({}, s.raw)
        raw.id = s.id
        raw.bot = s.bot
        raw.task = s.task
        out.push(raw)
      }
      return out
    }

    function save() {
      state.status = '保存中…'
      try {
        const info = ctx.api.call('host', 'workflow.save', {
          name: state.name.trim(),
          description: state.desc.trim(),
          steps: clean(),
        })
        apply(info)
        let sel = state.name.trim()
        if (info && info.workflows) {
          for (const f of info.workflows) if (f.name === sel) sel = f.name
        }
        loadDraft(sel)
        state.status = '已保存 ' + sel
      } catch (e) {
        state.status = '保存失败: ' + String(e)
      }
    }

    function askDelete() {
      state.confirmDel = true
      state.status = '再点一次「确认删除」就真的删掉 ' + state.sel
    }

    function doDelete() {
      try {
        const info = ctx.api.call('host', 'workflow.delete', state.sel)
        state.confirmDel = false
        state.sel = ''
        state.steps = []
        state.selStep = -1
        apply(info)
        state.status = '已删除'
      } catch (e) {
        state.confirmDel = false
        state.status = '删除失败: ' + String(e)
      }
    }

    function close() {
      state.open = false
    }

    reload()
    ctx.on('session', reload)
    ctx.on('open', function () {
      state.status = ''
      state.error = ''
      reload()
      state.open = true
    })
    return { state, theme, pick, newFlow, addStep, pickStep, applyEdits, move, removeStep, save, askDelete, doDelete, close }
  },
}

export const template = (
<Modal a-model={state.open} width="80%" height="82%" gap="0" padding="0" radius="12" a-bind:background={theme.elevated}>
    <Column fill gap="0">
      <Row height="48" padding="0,16" justify="space-between" align="center">
        <Row gap="8" align="center">
          <Text font-size="14" font-weight="600" a-bind:color={theme.fg}>任务编排</Text>
          <Text font-size="12" single-line max-width="560" a-bind:color={state.hintColor}>{state.hint}</Text>
        </Row>
        <Row a-on:click={close} width="32" height="32" align="center" justify="center" radius="8" cursor="pointer" hover-background="theme.border">
          <Text font-size="18" a-bind:color={theme.tertiary}>×</Text>
        </Row>
      </Row>
      <Row fill gap="0" align="start">
        <Column width="210" fill-y gap="6" padding="10,10,10,10" border="1" a-bind:border-color={theme.border}>
          <Row padding="0,8" justify="space-between" align="center">
            <Text font-size="12" font-weight="600" a-bind:color={theme.muted}>工作区编排</Text>
            <Button a-on:click={newFlow}>新建</Button>
          </Row>
          <Scroll fill-y grow>
            <Column gap="2">
              <Text a-if={state.flows.length === 0} font-size="12" padding="0,8" a-bind:color={theme.tertiary}>还没有编排,点「新建」画一条</Text>
              <Column a-for="f in state.flows" a-key={f.name} gap="1" padding="6,8" radius="6" transition="120"
                      a-bind:background={f.name === state.sel ? theme.border : theme.elevated} a-on:click={pick(f.name)}>
                <Row gap="6" align="center">
                  <Text font-size="12" single-line grow a-bind:color={theme.fg}>{f.name}</Text>
                  <Text font-size="12" a-bind:color={theme.tertiary}>{f.steps.length} 步</Text>
                </Row>
                <Text a-if={f.description !== ''} font-size="12" single-line a-bind:color={theme.muted}>{f.description}</Text>
              </Column>
            </Column>
          </Scroll>
        </Column>

        <Column grow fill-y gap="8" padding="10,12,12,12">
          <Row gap="6" align="center">
            <TextInput a-model={state.name} placeholder="编排名(字母/数字/点/下划线)" width="220" />
            <TextInput a-model={state.desc} placeholder="一句话说明(可空)" grow />
            <PrimaryButton a-on:click={save}>保存</PrimaryButton>
            <Button a-if={!state.confirmDel} a-on:click={askDelete}>删除</Button>
            <PrimaryButton a-if={state.confirmDel} a-on:click={doDelete}>确认删除</PrimaryButton>
          </Row>
          <Text a-if={state.status !== ''} font-size="12" a-bind:color={theme.tertiary}>{state.status}</Text>

          <Scroll grow fill-y fill-x clip radius="8" border="1" a-bind:border-color={theme.border} a-bind:background={theme.elevated}>
            <Column gap="0" fill-x padding="6,16">
              <Column a-if={state.steps.length === 0} fill gap="6" padding="120,24,0,24" align="center">
                <Text font-size="12" a-bind:color={theme.tertiary}>这条编排还是空的</Text>
                <Text font-size="12" a-bind:color={theme.muted}>用下面「+ 派活步骤」加一步:派给哪个成员、做什么</Text>
              </Column>
              <Column a-for="s in state.steps" a-key={s.key} fill-x gap="0" align="center">
                <Column a-if={s.i > 0} width="2" height="18" a-bind:background={theme.border} />
                <Row width="380" padding="8,10" radius="8" border="1" gap="8" cursor="pointer" transition="120"
                     a-bind:border-color={theme.border} a-bind:background={theme.elevated} a-on:click={pickStep(s.i)}>
                  <Text font-size="12" a-bind:color={s.statusColor}>{s.dot}</Text>
                  <Column gap="2" grow>
                    <Row gap="6" align="center">
                      <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>{s.id}</Text>
                      <Text font-size="12" a-bind:color={theme.fg}>{s.bot}</Text>
                      <Text a-if={s.status !== ''} font-size="12" a-bind:color={s.statusColor}>{s.status}</Text>
                    </Row>
                    <Text font-size="12" single-line a-bind:color={theme.tertiary}>{s.task}</Text>
                  </Column>
                </Row>
              </Column>
            </Column>
          </Scroll>

          <Row gap="6" align="center">
            <Button a-on:click={addStep}>+ 派活步骤</Button>
            <Button a-if={state.selStep >= 0} a-on:click={move(-1)}>上移</Button>
            <Button a-if={state.selStep >= 0} a-on:click={move(1)}>下移</Button>
            <Button a-if={state.selStep >= 0} a-on:click={removeStep}>删步骤</Button>
          </Row>
          <Text a-if={state.selStep < 0} font-size="12" a-bind:color={theme.muted}>点画布上的节点:可以改成员、任务说明与 id,再上移/下移/删除</Text>
          <Row a-if={state.selStep >= 0} gap="6" align="center">
            <TextInput a-model={state.editID} placeholder="步骤 id" width="150" />
            <TextInput a-model={state.editBot} placeholder="成员(id 或唯一名字)" width="220" />
            <TextInput a-model={state.editTask} placeholder="任务说明(目标 / 范围 / 验收)" grow />
            <Button a-on:click={applyEdits}>应用</Button>
          </Row>
        </Column>
      </Row>
      <Row padding="10,16" justify="end" gap="8" align="center">
        <Button a-on:click={close}>关闭</Button>
      </Row>
    </Column>
  </Modal>
)
