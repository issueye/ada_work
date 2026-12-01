// 运行时前置脚本：在入口模块求值之前补齐引擎缺少的全局。
//
// AbortController / AbortSignal 不在这里补了：它们由 moejs 的 webapi 提供
// （见 webapi.go）。为什么不能自己写一套：fetch 只接受 webapi 自己的
// AbortSignal 实例，两套类互相 instanceof 不成立，signal 会被当成非法类型；
// 而 fs / timers/promises / http 用的就是同一个全局，所以只能有一个来源。
//
// 这里只留引擎可能缺、而且与 webapi 无关的边角。
(function () {
  if (typeof globalThis.queueMicrotask !== "function") {
    globalThis.queueMicrotask = function queueMicrotask(fn) {
      Promise.resolve().then(fn);
    };
  }
})();
