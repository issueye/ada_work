import { reactive } from 'ada:surface'
export default {
  name: 'HelloCard',
  setup() {
    const state = reactive({ hint: '来自 ui/HelloCard.aui' })
    return { state }
  },
}

export const template = (
<Column gap="6" padding="8">
    <Text bold>UI demo</Text>
    <Text>{state.hint}</Text>
  </Column>
)

export const style = `
.hint { font-size: 12; color: #666666; }
`
