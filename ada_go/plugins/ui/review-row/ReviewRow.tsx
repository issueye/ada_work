export default {
  name: 'ReviewRow',
  setup(props, ctx) {
    const theme = ctx.theme() || {}

    function label() {
      const r = props.review || {}
      if (r.action !== 'remember') return '回顾 · 未记录'
      const n = Number(r.written) || 0
      const skills = Number(r.skillsWritten) || 0
      const kinds = Array.isArray(r.kinds) ? r.kinds.join(' / ') : ''
      const parts = []
      if (n > 0) parts.push('记住 ' + String(n) + ' 条')
      if (skills > 0) parts.push('生成 ' + String(skills) + ' 个技能')
      if (parts.length === 0) parts.push('记住 0 条')
      return '回顾 · ' + parts.join(' · ') + (kinds ? ' · ' + kinds : '')
    }

    function labelColor() {
      return props.review && props.review.action === 'remember'
        ? (theme.muted || theme.fg || '')
        : (theme.tertiary || '')
    }

    return { theme, label, labelColor }
  },
}

export const template = (
/* 宿主按消息 id 挂实例,props.review 是这一轮的回顾结果(null 表示没有)。
       没有结果就整块不渲染:宿主每帧都会调 Draw,不能留下一行空白。
       条件必须写在内层:编译器不允许根元素带 a-if。 */
  <Column gap="0">
    <Column a-if={props.review} gap="0" padding="2,4,2,0">
      <Row gap="6" align="center">
        <Icon name="sparkles" font-size="12" a-bind:color={theme.tertiary} />
        <Text font-size="12" font-weight="500" a-bind:color={labelColor()}>{label()}</Text>
        <Text a-if={props.review.reason !== ''} font-size="12" single-line grow basis="0" min-width="0"
              a-bind:color={theme.tertiary}>· {props.review.reason}</Text>
      </Row>
    </Column>
  </Column>
)
