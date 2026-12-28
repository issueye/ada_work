// 检查面板示例 的作者面类型声明(骨架版):全集用 ada pack -types 重新生成覆盖。
// 前端插件作者面(ada_tsx,ui.apiVersion 2):元素/原语在 mygo/ui,
// 宿主调用在 mygo/go(host.dispatch 异步,方法名即 ui.capabilities)。
declare module "mygo/ui" {
  export type Signal<T> = [() => T, (v: T | ((prev: T) => T)) => void];
  export type Style = Record<string, string | number | undefined>;
  export function createSignal<T>(initial: T): Signal<T>;
  export function createMemo<T>(fn: () => T): () => T;
  export function createEffect(fn: () => void): void;
  export function onCleanup(fn: () => void): void;
  export function onMount(fn: () => void): void;
  export function onUnmount(fn: () => void): void;
  /** 对象响应式:属性读写自动跟踪;数组不包装,须整体重赋值。 */
  export function reactive<T extends object>(initial: T): T;
  export function cx(...classes: Array<string | false | null | undefined | Record<string, boolean>>): Style;
  export function Show(props: { when: any; fallback?: any; children?: any }): any;
  export function For<T>(props: {
    each: readonly T[] | undefined | null;
    key?: (item: T, index: number) => string | number;
    fallback?: any;
    children: (item: T, index: () => number) => any;
  }): any;
  export interface CommonProps {
    style?: Style | Style[] | string;
    class?: string | (() => string);
    className?: string | (() => string);
    onClick?: (e: any) => void;
    tooltip?: string;
    disabled?: boolean;
    children?: any;
    [key: string]: any;
  }
  export function Column(props: CommonProps): any;
  export function Row(props: CommonProps): any;
  export function Box(props: CommonProps): any;
  export function ScrollView(props: CommonProps & { followEnd?: boolean; scrollKey?: string }): any;
  export function Text(props: CommonProps): any;
  export function Button(props: CommonProps & { label?: string }): any;
  export function PrimaryButton(props: CommonProps & { label?: string }): any;
  export function Icon(props: CommonProps & { name: string; size?: number; color?: string }): any;
  export function Image(props: CommonProps & { src: string; fit?: string }): any;
  export function Divider(props: CommonProps): any;
  export function Spacer(props: CommonProps): any;
  export function TextInput(props: CommonProps & { value?: string; placeholder?: string; onChange?: (v: string) => void; onSubmit?: (v: string) => void }): any;
  export function Checkbox(props: CommonProps & { checked?: boolean; label?: string; onChange?: (v: boolean) => void }): any;
  export function Segmented(props: CommonProps & { options: string[]; value?: string; onChange?: (v: string) => void }): any;
  export function Markdown(props: CommonProps & { text: string }): any;
  export function toast(message: string): void;
  export function announce(message: string): void;
}
declare module "mygo/go" {
  import type { Signal } from "mygo/ui";
  /** 本插件 ui.capabilities 声明的宿主方法。 */
  export type HostMethod = "host.bus.subscribe" | "host.bus.poll";
  export const host: {
    dispatch(method: HostMethod, ...args: any[]): Promise<any>;
  };
  export const hostEvents: { emit(event: string, payload?: any): void };
  export function onEvent(event: string, handler: (payload: any) => void): () => void;
  export function useSignal(name: "theme"): Signal<string>;
  export function useSignal<T = any>(name: string): Signal<T>;
}
