package adaindex

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"ada_chat/procplugin"
)

// Version 是 sidecar 自身版本，hello.version 自报，宿主可声明最低版本。
// 0.3.0 新增 index.rebuild 与 RootStatus 扩展字段；协议仍 v3 不升版。
const Version = "0.3.0"

// maxResultBytes 是单帧结果上限守卫：wire 单行上限 8MiB，留余量。
// limit 封顶 100 + snippet 截断后正常远低于此，这里是最后防线。
const maxResultBytes = 7 << 20

// Methods 返回 hello.methods 方法清单。
func Methods() []procplugin.MethodInfo {
	return []procplugin.MethodInfo{
		{Name: "index.open", Title: "打开工作区索引（引用计数+1，异步建索引）", Input: `{"root":"/abs/path"}`},
		{Name: "index.close", Title: "关闭工作区索引（引用计数-1）", Input: `{"root":"/abs/path"}`},
		{Name: "index.search", Title: "混合检索（BM25+向量 RRF）", Input: `{"root":"/abs/path","query":"...","limit":20,"mode":"hybrid"}`},
		{Name: "index.touch", Title: "同步更新指定文件到索引", Input: `{"root":"/abs/path","paths":["/abs/path/file.go"]}`},
		{Name: "index.status", Title: "索引状态（root 可空列全部）", Input: `{"root":"/abs/path"}`},
		{Name: "index.rebuild", Title: "清缓存并全量重扫重建（root 须已打开，异步构建）", Input: `{"root":"/abs/path"}`},
	}
}

// RunWorker 在 stdin/stdout 上跑 procplugin RPC 服务（协议 v3）。
// hello 声明 extensions:["index"]；事件帧 index.progress /
// index.changed 主动推送。优雅停机（proc.shutdown）与 stdin EOF
// 都经 OnShutdown 钩子关闭全部工作区并压实落盘 delta 后才收尾。
func RunWorker(in io.Reader, out io.Writer, cfg Config) error {
	engine, err := NewEngine(cfg)
	if err != nil {
		return err
	}
	srv := procplugin.NewServer(procplugin.ServerInfo{
		Server: "ada_index", Version: Version, Protocol: procplugin.Protocol,
		ProcessID: "ada_index", Extensions: []string{"index"},
	}, in, out)
	engine.emit = func(event string, payload any) {
		if err := srv.Emit(event, payload); err != nil {
			engine.logf("发事件 %s 失败: %v", event, err)
		}
	}
	handlers := map[string]procplugin.Handler{
		"index.open": func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			var params OpenParams
			if err := decodeParams(raw, &params); err != nil {
				return nil, err
			}
			result, err := engine.Open(ctx, params)
			return marshalResult(result, err)
		},
		"index.close": func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			var params CloseParams
			if err := decodeParams(raw, &params); err != nil {
				return nil, err
			}
			result, err := engine.CloseRoot(params)
			return marshalResult(result, err)
		},
		"index.search": func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			var params SearchParams
			if err := decodeParams(raw, &params); err != nil {
				return nil, err
			}
			result, err := engine.Search(ctx, params)
			if err != nil {
				return nil, err
			}
			// 单帧守卫：超限逐条丢尾部命中直至装得下。
			for len(result.Hits) > 0 {
				rawResult, err := json.Marshal(result)
				if err != nil {
					return nil, err
				}
				if len(rawResult) <= maxResultBytes {
					return rawResult, nil
				}
				result.Hits = result.Hits[:len(result.Hits)-1]
			}
			return json.Marshal(result)
		},
		"index.touch": func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			var params TouchParams
			if err := decodeParams(raw, &params); err != nil {
				return nil, err
			}
			result, err := engine.Touch(ctx, params)
			return marshalResult(result, err)
		},
		"index.status": func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			var params StatusParams
			if len(raw) > 0 {
				if err := decodeParams(raw, &params); err != nil {
					return nil, err
				}
			}
			return marshalResult(engine.Status(params), nil)
		},
		"index.rebuild": func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			var params RebuildParams
			if err := decodeParams(raw, &params); err != nil {
				return nil, err
			}
			result, err := engine.Rebuild(ctx, params)
			return marshalResult(result, err)
		},
	}
	// 停机落盘钩子：压实 delta 成新基线后才回 shutdown ack，
	// 宿主 ShutdownTimeout 需给压实留足时间（见宿主 index.go）。
	srv.OnShutdown(engine.Close)
	for _, info := range Methods() {
		if err := srv.HandleMethod(info, handlers[info.Name]); err != nil {
			engine.Close()
			return err
		}
	}
	if err := srv.Serve(); err != nil {
		return fmt.Errorf("ada_index RPC: %w", err)
	}
	return nil
}

func decodeParams(raw json.RawMessage, params any) error {
	if len(raw) == 0 {
		return fmt.Errorf("ada_index: 参数不能为空")
	}
	if err := json.Unmarshal(raw, params); err != nil {
		return fmt.Errorf("ada_index: 参数解析失败: %w", err)
	}
	return nil
}

func marshalResult(result any, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}
