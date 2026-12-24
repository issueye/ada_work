package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"

	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// store 的边界。超出时明确报错,不静默截断。
// ada:session 本体已迁 seam/session 的 hostmod 贡献者;这里只剩
// 插件私有 KV(ctx.store / ada:store / ctx.sessionStore)这一机制。
const (
	maxStoreKeyBytes   = 128
	maxStoreValueBytes = 64 << 10
	maxStoreEntries    = 1000
	// 会话级 store 的边界:作用域数按 LRU 淘汰,单作用域键数有上限。
	// 这些是「派生状态」而不是持久化:超出就报错,不能悄悄丢数据。
	maxSessionScopes    = 64
	maxSessionStoreKeys = 256
)

// sessionScope 从调用 ctx 取当前会话 id,用于 ctx.sessionStore 的作用域。
//
// 没有会话上下文时**必须报错**,不能回落到全局 store:插件共享一个进程,
// 回落会让 A 会话写下的状态在 B 会话里出现,而这种串味在界面上看不出来。
func sessionScope(ctx context.Context) (string, error) {
	sess, ok := session.FromContext(ctx)
	if !ok || sess == nil || sess.ID() == "" {
		return "", fmt.Errorf("ctx.sessionStore 只能在有会话上下文的调用里使用(当前没有会话)")
	}
	return sess.ID(), nil
}

// pluginStore 是插件私有 KV:进程内、随插件卸载丢弃。
//
// 它不是持久存储:持久化需要 storage seam,当前未实现。
type pluginStore struct {
	mu   sync.Mutex
	data map[string]string
	// scopes 是会话级作用域:key 是会话 id。按 LRU 淘汰(最久未用的在 order 头部),
	// 让长生命周期进程不会因为历史会话无限增长。
	scopes map[string]map[string]string
	order  []string
}

func newPluginStore() *pluginStore {
	return &pluginStore{data: make(map[string]string), scopes: make(map[string]map[string]string)}
}

func (s *pluginStore) get(_ context.Context, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data[key]
	if !ok {
		return "null", nil
	}
	return v, nil
}

func (s *pluginStore) set(_ context.Context, key, valueJSON string) error {
	if key == "" || len(key) > maxStoreKeyBytes {
		return fmt.Errorf("ctx.store.set 的 key 必须非空且不超过 %d 字节", maxStoreKeyBytes)
	}
	if len(valueJSON) > maxStoreValueBytes {
		return fmt.Errorf("ctx.store.set 的 value 超过 %d 字节", maxStoreValueBytes)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.data[key]; !exists && len(s.data) >= maxStoreEntries {
		return fmt.Errorf("ctx.store 已满(%d 个键)", maxStoreEntries)
	}
	s.data[key] = valueJSON
	return nil
}

func (s *pluginStore) del(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, key)
	return nil
}

func (s *pluginStore) list(_ context.Context, prefix string) (string, error) {
	s.mu.Lock()
	keys := make([]string, 0, len(s.data))
	for k := range s.data {
		if prefix == "" || len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			keys = append(keys, k)
		}
	}
	s.mu.Unlock()
	sort.Strings(keys)
	b, err := json.Marshal(keys)
	if err != nil {
		return "", fmt.Errorf("ctx.store.list 编码失败: %w", err)
	}
	return string(b), nil
}

// touchScope 把已存在的会话作用域挪到 LRU 末尾。调用方必须已持有 s.mu。
// 已经在末尾时直接返回:同一会话连续读写是常见路径,不必每次都搬。
func (s *pluginStore) touchScope(id string) {
	if n := len(s.order); n > 0 && s.order[n-1] == id {
		return
	}
	for i, v := range s.order {
		if v == id {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
	s.order = append(s.order, id)
}

// scopeFor 取(或按需创建)会话作用域,并按 LRU 淘汰保证作用域数不超上限。
// 调用方必须已持有 s.mu。
func (s *pluginStore) scopeFor(id string) map[string]string {
	if data, ok := s.scopes[id]; ok {
		s.touchScope(id)
		return data
	}
	for len(s.order) >= maxSessionScopes {
		oldest := s.order[0]
		s.order = s.order[1:]
		delete(s.scopes, oldest)
	}
	data := make(map[string]string)
	s.scopes[id] = data
	s.order = append(s.order, id)
	return data
}

// getScoped 读会话级键;作用域或键不存在时返回 "null"(与全局 store 一致)。
// 读不创建作用域:只读访问不该把会话塞进 LRU,挤掉真正有写入的会话。
func (s *pluginStore) getScoped(_ context.Context, id, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.scopes[id]
	if !ok {
		return "null", nil
	}
	// 命中作用域就刷新 LRU,包括键不存在的情况:这次访问说明会话仍在使用。
	s.touchScope(id)
	v, ok := data[key]
	if !ok {
		return "null", nil
	}
	return v, nil
}

// setScoped 写会话级键;键与值的长度上限与全局 store 相同,
// 单作用域的键数上限单独设(maxSessionStoreKeys)。
func (s *pluginStore) setScoped(_ context.Context, id, key, valueJSON string) error {
	if key == "" || len(key) > maxStoreKeyBytes {
		return fmt.Errorf("ctx.sessionStore.set 的 key 必须非空且不超过 %d 字节", maxStoreKeyBytes)
	}
	if len(valueJSON) > maxStoreValueBytes {
		return fmt.Errorf("ctx.sessionStore.set 的 value 超过 %d 字节", maxStoreValueBytes)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data := s.scopeFor(id)
	if _, exists := data[key]; !exists && len(data) >= maxSessionStoreKeys {
		return fmt.Errorf("ctx.sessionStore 的本会话已有 %d 个键,超过上限", maxSessionStoreKeys)
	}
	data[key] = valueJSON
	return nil
}

// delScoped 删除会话级键;不存在时静默成功(与全局 store 的 delete 一致)。
func (s *pluginStore) delScoped(_ context.Context, id, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if data, ok := s.scopes[id]; ok {
		delete(data, key)
		s.touchScope(id)
	}
	return nil
}

// listScoped 列出会话级键(按前缀),返回与全局 store 相同的 JSON 字符串数组。
func (s *pluginStore) listScoped(_ context.Context, id, prefix string) (string, error) {
	s.mu.Lock()
	keys := make([]string, 0, len(s.scopes[id]))
	for k := range s.scopes[id] {
		if prefix == "" || len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			keys = append(keys, k)
		}
	}
	if _, ok := s.scopes[id]; ok {
		s.touchScope(id)
	}
	s.mu.Unlock()
	sort.Strings(keys)
	b, err := json.Marshal(keys)
	if err != nil {
		return "", fmt.Errorf("ctx.sessionStore.list 编码失败: %w", err)
	}
	return string(b), nil
}
