import { Column, Icon, Row, Show, Text } from "mygo/ui"
import { useSignal } from "mygo/go"

export default function ReviewRow(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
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
      ? theme().muted
      : theme().tertiary
  }
  return (
    /* 宿主按消息 id 挂实例,props.review 是这一轮的回顾结果(null 表示没有)。
    没有结果就整块不渲染:宿主每帧都会调 Draw,不能留下一行空白。
    条件必须写在内层:编译器不允许根元素带 a-if。
    批1 对话极简化:机器人轮次的回顾进头部「详情」弹窗,对话区
    不再渲染本行;AGENT 轮次保持原样。 */
    <Column class="gap-0">
      <Show when={props.review && props.execMode !== 'robot'}>
        <Column class="gap-0 py-0.5 pr-1 pl-0">
        <Row class="gap-1.5 items-center">
          <Icon name="sparkles" class="text-[12px] text-tertiary" />
          <Text class="text-[12px] font-medium" style={{ color: labelColor() }}>{label()}</Text>
          <Show when={props.review.reason !== ''}>
            <Text tooltip={props.review.reason} class="text-[12px] truncate grow basis-0 min-w-0 text-tertiary">
            · 
            {props.review.reason}
          </Text>
          </Show>
        </Row>
      </Column>
      </Show>
    </Column>
  )
}

