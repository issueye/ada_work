package uipack

import (
	"fmt"
	"sort"
	"strings"

	"github.com/issueye/ada_go_v2/platform/plugin"
)

// TypesName 是生成的作者面类型声明文件名(放 ui 目录)。
const TypesName = "ada-plugin.d.ts"

// Types 生成作者面 d.ts:mygo/ui 元素与原语、mygo/app 能力面、
// mygo/go 宿主面。dispatch 的方法联合类型来自清单 ui.capabilities
// (通配声明放宽为 string),作者在编辑器里写错方法名即报错;
// 运行期仍由宿主 Authorize 逐调用复核,类型只是提前撞墙。
func Types(m *plugin.Manifest) string {
	var b strings.Builder
	b.WriteString("// 由 ada pack -types 生成,勿手改;能力声明变化后重新生成。\n")
	b.WriteString("// 前端插件作者面(ada_tsx,ui.apiVersion 2):元素/原语在 mygo/ui,\n")
	b.WriteString("// 宿主调用在 mygo/go(host.dispatch 异步,方法名即 ui.capabilities)。\n\n")
	b.WriteString(uiTypes)
	b.WriteString(appTypes)
	b.WriteString(goTypes(m))
	return b.String()
}

func goTypes(m *plugin.Manifest) string {
	var caps []string
	wildcard := false
	if m != nil && m.UI != nil {
		for _, c := range m.UI.Capabilities {
			if strings.Contains(c, "*") {
				wildcard = true
				continue
			}
			caps = append(caps, c)
		}
	}
	sort.Strings(caps)
	method := "string"
	if !wildcard && len(caps) > 0 {
		quoted := make([]string, len(caps))
		for i, c := range caps {
			quoted[i] = fmt.Sprintf("%q", c)
		}
		method = strings.Join(quoted, " | ")
	}
	return fmt.Sprintf(`
declare module "mygo/go" {
  import type { Signal } from "mygo/ui";

  /** 本插件 ui.capabilities 声明的宿主方法(通配声明时为 string)。 */
  export type HostMethod = %s;

  export const host: {
    /** 异步调用宿主服务;未声明的方法被宿主拒绝(Promise reject)。 */
    dispatch(method: HostMethod, ...args: any[]): Promise<any>;
  };

  export const hostEvents: {
    /** 向宿主发事件;宿主按插件身份加名空间 plugin.<id>.<event>。 */
    emit(event: string, payload?: any): void;
  };

  /** 订阅宿主事件(名空间 plugin.<id>.<event>);返回退订函数。 */
  export function onEvent(event: string, handler: (payload: any) => void): () => void;
  export function emit(event: string, payload?: any): void;
  /** 读宿主下发的信号;theme 是主题令牌 JSON 字符串。 */
  export function useSignal<T = any>(name: string): Signal<T>;
  export function useSignal(name: "theme"): Signal<string>;
}
`, method)
}

const appTypes = `
declare module "mygo/app" {
  /** toast/announce/shortcut/theme/clipboard/openURL 按信任等级与
   *  ui.capabilities 裁剪:未授权时调用静默无效或 reject。 */
  export function flush(): void;
  export function createStyle(style: Style | string): Style;
  /** 条件拼接 tailwind 类名,返回可进 style 数组的编译句柄。 */
  export function cx(...classes: Array<string | false | null | undefined | Record<string, boolean>>): Style;
  export function createPath(): any;
  export function onShortcut(combo: string, handler: () => void): () => void;
  export function toast(message: string): void;
  export function toastAction(message: string, actionLabel: string, onAction: () => void): void;
  export function announce(message: string): void;
  export function openURL(url: string): Promise<void>;
  export const clipboard: { read(): Promise<string>; write(text: string): Promise<void> };
  export function useTheme(): () => Record<string, string>;
  export function setTheme(name: string): void;
}
`

const uiTypes = `declare module "mygo/ui" {
  export type Signal<T> = [() => T, (v: T | ((prev: T) => T)) => void];
  export type Accessor<T> = () => T;
  export type Style = Record<string, string | number | undefined>;
  export type Child = any;

  // —— 响应式原语 ——
  export function createSignal<T>(initial: T): Signal<T>;
  export function createMemo<T>(fn: () => T): Accessor<T>;
  export function createEffect(fn: () => void): void;
  export function onCleanup(fn: () => void): void;
  export function onMount(fn: () => void): void;
  export function onUnmount(fn: () => void): void;
  export function untrack<T>(fn: () => T): T;
  export function batch<T>(fn: () => T): T;
  /** 对象响应式:属性读写自动跟踪;数组不包装,须整体重赋值。 */
  export function reactive<T extends object>(initial: T): T;
  export const computed: typeof createMemo;
  export function watch<T>(source: () => T, cb: (value: T, prev: T) => void): void;

  // —— 结构原语 ——
  export function Show(props: { when: any; fallback?: Child; children?: Child }): Child;
  export function For<T>(props: {
    each: readonly T[] | undefined | null;
    key?: (item: T, index: number) => string | number;
    fallback?: Child;
    children: (item: T, index: Accessor<number>) => Child;
  }): Child;
  export function List(props: CommonProps & { each?: readonly any[]; children?: Child }): Child;
  export function Dynamic(props: CommonProps & { component?: any }): Child;
  export function Fragment(props: { children?: Child }): Child;

  // —— 通用 props ——
  export interface CommonProps {
    style?: Style | Style[] | string;
    /** tailwind 类名字符串(语义色 bg-panel/text-muted 等);class 先、style 后覆盖。 */
    class?: string | (() => string);
    className?: string | (() => string);
    key?: string | number;
    ref?: (el: any) => void;
    onClick?: (e: any) => void;
    onHover?: (e: any) => void;
    onPress?: (e: any) => void;
    onPointer?: (e: any) => void;
    onPointerMove?: (e: any) => void;
    onKey?: (e: any) => void;
    onKeyUp?: (e: any) => void;
    onFocus?: (e: any) => void;
    onFocusLeave?: (e: any) => void;
    onScroll?: (e: any) => void;
    onActivate?: (e: any) => void;
    tooltip?: string;
    disabled?: boolean;
    focusable?: boolean;
    autoFocus?: boolean;
    selectable?: boolean;
    readOnly?: boolean;
    dragWindow?: boolean;
    role?: string;
    /** 无障碍选中态(tab/radio/checkbox 行;只报语义不改外观,选中面自己画)。 */
    selected?: boolean;
    checked?: boolean;
    /** 整组一个 Tab 停靠点,方向键/Home/End 组内移焦。 */
    focusGroup?: "horizontal" | "vertical" | "both";
    expanded?: boolean;
    children?: Child;
  }
  export interface ContainerProps extends CommonProps {
    gap?: number;
    padding?: number | string;
    align?: string;
    justify?: string;
  }
  export interface TextProps extends CommonProps {
    color?: string;
    fontSize?: number;
    fontWeight?: number | string;
    fontFamily?: string;
    lineHeight?: number;
    maxLines?: number;
  }
  export interface InputProps extends CommonProps {
    value?: string;
    placeholder?: string;
    password?: boolean;
    multiline?: boolean;
    maxLength?: number;
    onChange?: (value: string) => void;
    onSubmit?: (value: string) => void;
  }

  // —— 元素 ——
  export function Column(props: ContainerProps): Child;
  export function Row(props: ContainerProps): Child;
  export function Box(props: ContainerProps): Child;
  export function ZStack(props: ContainerProps): Child;
  export function Canvas(props: CommonProps & { onDraw?: (ctx: any) => void }): Child;
  export function ScrollView(props: ContainerProps & { followEnd?: boolean; scrollKey?: string; scrollbars?: boolean }): Child;
  export function Spacer(props: CommonProps): Child;
  export function Divider(props: CommonProps): Child;
  export function Text(props: TextProps): Child;
  export function Button(props: CommonProps & { label?: string }): Child;
  export function PrimaryButton(props: CommonProps & { label?: string }): Child;
  export function Badge(props: CommonProps & { label?: string }): Child;
  export function Link(props: CommonProps & { label?: string; href?: string }): Child;
  export function Spinner(props: CommonProps): Child;
  export function ProgressBar(props: CommonProps & { value?: number; max?: number }): Child;
  export function Meter(props: CommonProps & { value?: number; min?: number; max?: number }): Child;
  export function Avatar(props: CommonProps & { name?: string; src?: string }): Child;
  export function TextInput(props: InputProps): Child;
  export function SearchField(props: InputProps): Child;
  export function NumberInput(props: CommonProps & { value?: number; min?: number; max?: number; step?: number; onChange?: (value: number) => void }): Child;
  export function EditableText(props: InputProps): Child;
  export function Checkbox(props: CommonProps & { checked?: boolean; label?: string; onChange?: (checked: boolean) => void }): Child;
  export function Switch(props: CommonProps & { checked?: boolean; on?: boolean; onChange?: (checked: boolean) => void }): Child;
  export function Toggle(props: CommonProps & { checked?: boolean; label?: string; onChange?: (checked: boolean) => void }): Child;
  export function Radio(props: CommonProps & { checked?: boolean; label?: string; value?: string; onChange?: (value: string) => void }): Child;
  export function RadioGroup(props: CommonProps & { options: string[]; value?: string; onChange?: (value: string) => void }): Child;
  export function Slider(props: CommonProps & { value?: number; min?: number; max?: number; step?: number; onChange?: (value: number) => void }): Child;
  export function StepSlider(props: CommonProps & { value?: number; min?: number; max?: number; step?: number; onChange?: (value: number) => void }): Child;
  export function Stepper(props: CommonProps & { value?: number; min?: number; max?: number; step?: number; onChange?: (value: number) => void }): Child;
  export function Rating(props: CommonProps & { value?: number; max?: number; onChange?: (value: number) => void }): Child;
  export function Select(props: CommonProps & { options: string[]; labels?: string[]; value?: string; onChange?: (value: string) => void }): Child;
  export function Segmented(props: CommonProps & { options: string[]; labels?: string[]; value?: string; onChange?: (value: string) => void }): Child;
  export function Tabs(props: CommonProps & { options: string[]; labels?: string[]; value?: string; onChange?: (value: string) => void }): Child;
  export function TabPanels(props: ContainerProps & { index?: number }): Child;
  export function Accordion(props: ContainerProps): Child;
  export function AccordionItem(props: ContainerProps & { title?: string; open?: boolean }): Child;
  export function Collapsible(props: ContainerProps & { title?: string; open?: boolean }): Child;
  export function Dialog(props: ContainerProps & { open?: boolean; title?: string; onChange?: (open: boolean) => void }): Child;
  export function Overlay(props: ContainerProps & { open?: boolean }): Child;
  export function Sidebar(props: ContainerProps): Child;
  export function SidebarSection(props: ContainerProps & { title?: string }): Child;
  export function SidebarItem(props: CommonProps & { label?: string; selected?: boolean }): Child;
  export function Toolbar(props: ContainerProps): Child;
  export function Form(props: ContainerProps & { onSubmit?: () => void }): Child;
  export function Field(props: ContainerProps & { label?: string }): Child;
  export function Fieldset(props: ContainerProps & { legend?: string }): Child;
  export function Icon(props: CommonProps & { name: string; size?: number; color?: string }): Child;
  export function Image(props: CommonProps & { src: string; fit?: string }): Child;
  export function Markdown(props: TextProps & { text: string }): Child;
  export function AlertDialog(props: CommonProps & {
    open?: boolean;
    title?: string;
    message?: string;
    buttons?: string | string[];
    onAction?: (e: { index: number; label: string }) => void;
    onChange?: (open: boolean) => void;
  }): Child;
  export function Modal(props: ContainerProps & { open?: boolean; title?: string; onChange?: (open: boolean) => void }): Child;
  export function Popover(props: CommonProps & { open?: boolean; placement?: string; onChange?: (open: boolean) => void }): Child;
  export function Split(props: CommonProps & { vertical?: boolean; size?: number; onChange?: (size: number) => void }): Child;

  export function flush(): void;
  export function createStyle(style: Style | string): Style;
  /** 条件拼接 tailwind 类名,返回可进 style 数组的编译句柄。 */
  export function cx(...classes: Array<string | false | null | undefined | Record<string, boolean>>): Style;
  export function createPath(): any;
  export function onShortcut(combo: string, handler: () => void): () => void;
  export function toast(message: string): void;
  export function toastAction(message: string, actionLabel: string, onAction: () => void): void;
  export function announce(message: string): void;
  export function openURL(url: string): Promise<void>;
  export const clipboard: { read(): Promise<string>; write(text: string): Promise<void> };
  export function useTheme(): () => Record<string, string>;
  export function setTheme(name: string): void;
}
`
