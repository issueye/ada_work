package ipc_test

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/issueye/ada_jsrt/ipc"
)

// TestStreamOrderAndFinal 守住「增量块按序到达、最终结果在块之后」。
func TestStreamOrderAndFinal(t *testing.T) {
	a, b := connPair(t)
	b.HandleStream("count", func(_ context.Context, _ ipc.Request, s *ipc.StreamSender) (any, error) {
		if !s.Enabled() {
			return nil, errors.New("流式请求应 Enabled")
		}
		for i := 1; i <= 50; i++ {
			if err := s.Send(map[string]any{"n": i}); err != nil {
				return nil, err
			}
		}
		return map[string]any{"total": 50}, nil
	})
	var got []int
	var out struct {
		Total int `json:"total"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := a.CallStream(ctx, "count", nil, func(c ipc.Chunk) error {
		var v struct {
			N int `json:"n"`
		}
		if err := json.Unmarshal(c.Data, &v); err != nil {
			return err
		}
		if c.Seq != uint64(len(got)+1) {
			return fmt.Errorf("序号乱了: %d", c.Seq)
		}
		got = append(got, v.N)
		return nil
	}, &out)
	if err != nil {
		t.Fatalf("流式调用失败: %v", err)
	}
	if len(got) != 50 || got[49] != 50 || out.Total != 50 {
		t.Fatalf("块或最终结果不对: got=%v out=%+v", got, out)
	}
}

// TestStreamBackpressureSlowConsumer 守住背压:消费者卡住时发送方
// 停在窗口处,不无限缓冲;放行后全部块按序到达。
func TestStreamBackpressureSlowConsumer(t *testing.T) {
	a, b := connPair(t)
	var sent atomic.Int64
	b.HandleStream("flood", func(_ context.Context, _ ipc.Request, s *ipc.StreamSender) (any, error) {
		for i := 1; i <= 20; i++ {
			if err := s.Send(map[string]any{"n": i}); err != nil {
				return nil, err
			}
			sent.Store(int64(i))
		}
		return map[string]any{"done": true}, nil
	})
	release := make(chan struct{})
	var once sync.Once
	var consumed atomic.Int64
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		done <- a.CallStream(ctx, "flood", nil, func(c ipc.Chunk) error {
			consumed.Add(1)
			once.Do(func() { <-release }) // 第一块就卡住:不 ack
			return nil
		}, nil, ipc.WithStreamWindow(2))
	}()
	// 窗口=2:发送方发满 2 块后必须停住。给它足够时间证明「停住」,
	// 而不是靠睡等断言成功——断言的是上界,睡只是让它有机会越界。
	waitFor(t, "发送方发满窗口", func() bool { return sent.Load() >= 2 })
	time.Sleep(150 * time.Millisecond)
	if n := sent.Load(); n != 2 {
		t.Fatalf("慢消费者下发送方应停在窗口 2,实际已发 %d(无限缓冲?)", n)
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("放行后流式调用失败: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("放行后没有完成")
	}
	if consumed.Load() != 20 || sent.Load() != 20 {
		t.Fatalf("块数不对: consumed=%d sent=%d", consumed.Load(), sent.Load())
	}
}

// TestStreamCancelPropagates 守住取消传播:调用方 ctx 取消 →
// 对端 handler 的 ctx 取消、阻塞中的 Send 醒来、连接继续可用。
func TestStreamCancelPropagates(t *testing.T) {
	a, b := connPair(t)
	handlerCtxDone := make(chan struct{})
	b.HandleStream("forever", func(ctx context.Context, _ ipc.Request, s *ipc.StreamSender) (any, error) {
		defer close(handlerCtxDone)
		for i := 0; ; i++ {
			if err := s.Send(map[string]any{"n": i}); err != nil {
				return nil, err
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(10 * time.Millisecond):
			}
		}
	})
	b.Handle("ping", func(context.Context, ipc.Request) (any, error) {
		return map[string]any{"pong": true}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	seen := 0
	err := a.CallStream(ctx, "forever", nil, func(c ipc.Chunk) error {
		seen++
		if seen == 3 {
			cancel()
		}
		return nil
	}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("应为 context.Canceled: %v", err)
	}
	select {
	case <-handlerCtxDone:
	case <-time.After(2 * time.Second):
		t.Fatal("取消没有传播到对端 handler")
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	var out struct {
		Pong bool `json:"pong"`
	}
	if err := a.Call(ctx2, "ping", nil, &out); err != nil || !out.Pong {
		t.Fatalf("取消后连接不可用: err=%v out=%+v", err, out)
	}
}

// TestStreamConsumerErrorCancels 守住「onChunk 报错 = 取消对端」。
func TestStreamConsumerErrorCancels(t *testing.T) {
	a, b := connPair(t)
	stopped := make(chan struct{})
	b.HandleStream("loop", func(ctx context.Context, _ ipc.Request, s *ipc.StreamSender) (any, error) {
		defer close(stopped)
		for i := 0; ; i++ {
			if err := s.Send(map[string]any{"n": i}); err != nil {
				return nil, err
			}
		}
	})
	myErr := errors.New("消费者不要了")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := a.CallStream(ctx, "loop", nil, func(c ipc.Chunk) error { return myErr }, nil)
	if !errors.Is(err, myErr) {
		t.Fatalf("应原样返回消费者错误: %v", err)
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("消费者报错后对端没有停")
	}
}

// TestStreamLargeBinary 守住大载荷:总量超过 8 MiB 单行上限,
// 靠原始字节分帧传完,没有 base64 膨胀,每块不超块上限。
// 单行上限故意压到 128 KiB,证明载荷根本不走行。
func TestStreamLargeBinary(t *testing.T) {
	a, b := connPair(t, ipc.WithMaxLine(128<<10))
	const total = 9<<20 + 12345 // > 8 MiB 且不是块大小的整数倍
	payload := make([]byte, total)
	for i := range payload {
		payload[i] = byte(i*31 + i>>8)
	}
	wantHash := sha256.Sum256(payload)
	b.HandleStream("blob", func(_ context.Context, _ ipc.Request, s *ipc.StreamSender) (any, error) {
		if err := s.Send(map[string]any{"kind": "blob", "bytes": total}); err != nil {
			return nil, err
		}
		if err := s.SendBytes(payload); err != nil {
			return nil, err
		}
		return map[string]any{"sha256": hex.EncodeToString(wantHash[:])}, nil
	})
	h := sha256.New()
	var gotBytes, chunks int
	var out struct {
		Sha256 string `json:"sha256"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := a.CallStream(ctx, "blob", nil, func(c ipc.Chunk) error {
		if c.Binary != nil {
			chunks++
			if len(c.Binary) > ipc.DefaultChunkBytes {
				return fmt.Errorf("二进制块 %d 字节超过块上限", len(c.Binary))
			}
			gotBytes += len(c.Binary)
			h.Write(c.Binary)
		}
		return nil
	}, &out)
	if err != nil {
		t.Fatalf("大载荷流式失败: %v", err)
	}
	if gotBytes != total || hex.EncodeToString(h.Sum(nil)) != out.Sha256 {
		t.Fatalf("载荷损坏: got=%d want=%d hash 对不上", gotBytes, total)
	}
	if chunks < total/ipc.DefaultChunkBytes {
		t.Fatalf("块数太少,没有切分? chunks=%d", chunks)
	}
}

// TestStreamBinaryNotNegotiated 守住「未协商 binary 就一字节不发」:
// 原始字节发给不懂的对端会打乱它的行解析,必须明示报错。
func TestStreamBinaryNotNegotiated(t *testing.T) {
	a, b := connPair(t)
	b.HandleStream("blob", func(_ context.Context, _ ipc.Request, s *ipc.StreamSender) (any, error) {
		err := s.SendBytes([]byte("secret-bytes"))
		var rerr *ipc.Error
		if !errors.As(err, &rerr) || rerr.Code != ipc.CodeUnauthorized {
			return nil, fmt.Errorf("SendBytes 应回 %d,实际 %v", ipc.CodeUnauthorized, err)
		}
		return map[string]any{"refused": true}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out struct {
		Refused bool `json:"refused"`
	}
	err := a.CallStream(ctx, "blob", nil, func(c ipc.Chunk) error {
		return fmt.Errorf("不该收到块: %+v", c)
	}, &out, ipc.WithoutBinary())
	if err != nil || !out.Refused {
		t.Fatalf("未协商 binary 的处理不对: err=%v out=%+v", err, out)
	}
}

// TestStreamOldHandlerCompat 守住旧 handler:CallStream 调普通
// Handler 只有最终结果,没有块,也不报错。
func TestStreamOldHandlerCompat(t *testing.T) {
	a, b := connPair(t)
	b.Handle("echo", func(_ context.Context, req ipc.Request) (any, error) {
		return map[string]any{"params": json.RawMessage(req.Params)}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out struct {
		Params struct {
			X int `json:"x"`
		} `json:"params"`
	}
	err := a.CallStream(ctx, "echo", map[string]any{"x": 7}, func(c ipc.Chunk) error {
		return fmt.Errorf("旧 handler 不该发块")
	}, &out)
	if err != nil || out.Params.X != 7 {
		t.Fatalf("旧 handler 兼容失败: err=%v out=%+v", err, out)
	}
}

// TestStreamOldClientCompat 守住旧对端:不带 stream 字段的普通请求
// 调流式 handler,增量被丢弃、只回最终结果,线上不出现 $/stream 帧。
// 用原始帧模拟真旧客户端(它根本不知道 stream 字段)。
func TestStreamOldClientCompat(t *testing.T) {
	conn, in, out := rawPair(t)
	conn.HandleStream("count", func(_ context.Context, _ ipc.Request, s *ipc.StreamSender) (any, error) {
		if s.Enabled() {
			return nil, errors.New("旧请求不该 Enabled")
		}
		for i := 0; i < 5; i++ {
			if err := s.Send(map[string]any{"n": i}); err != nil {
				return nil, err
			}
		}
		if err := s.SendBytes([]byte("raw")); err != nil {
			return nil, err
		}
		return map[string]any{"total": 5}, nil
	})
	if _, err := io.WriteString(in, `{"jsonrpc":"2.0","id":"old1","method":"count","params":{}}`+"\n"); err != nil {
		t.Fatal(err)
	}
	// 第一帧就必须是最终响应:若有 $/stream 帧混进来,这里会读到它。
	line, err := out.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(line, "$/stream") {
		t.Fatalf("旧对端收到了流式帧: %s", line)
	}
	var resp struct {
		ID     string `json:"id"`
		Result struct {
			Total int `json:"total"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil || resp.ID != "old1" || resp.Result.Total != 5 {
		t.Fatalf("旧对端响应不对: %s err=%v", line, err)
	}
}

// TestStreamOldServerCompat 守住旧服务端:手写一个不懂 stream 字段的
// 对端(忽略未知字段、只回最终结果),CallStream 应等价于普通 Call。
func TestStreamOldServerCompat(t *testing.T) {
	clientEnd, serverEnd := net.Pipe()
	a := ipc.New(context.Background(), clientEnd)
	t.Cleanup(func() { _ = a.Close(); _ = serverEnd.Close() })
	go func() {
		r := bufio.NewReader(serverEnd)
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		// 旧服务端视角:只认 id/method/params,stream 字段看不懂就忽略。
		var req struct {
			ID     string `json:"id"`
			Method string `json:"method"`
		}
		_ = json.Unmarshal([]byte(line), &req)
		_, _ = io.WriteString(serverEnd,
			fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":{"method":%q}}`+"\n", req.ID, req.Method))
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out struct {
		Method string `json:"method"`
	}
	err := a.CallStream(ctx, "legacy", nil, func(c ipc.Chunk) error {
		return fmt.Errorf("旧服务端不该发块")
	}, &out)
	if err != nil || out.Method != "legacy" {
		t.Fatalf("旧服务端兼容失败: err=%v out=%+v", err, out)
	}
}

// TestStreamChunkTooLarge 守住 JSON 块上限:超限明示 CodeFrameLimit,
// 而不是把一帧撑到撞单行上限才失败。
func TestStreamChunkTooLarge(t *testing.T) {
	a, b := connPair(t)
	b.HandleStream("big", func(_ context.Context, _ ipc.Request, s *ipc.StreamSender) (any, error) {
		err := s.Send(map[string]any{"pad": strings.Repeat("x", ipc.DefaultChunkBytes)})
		var rerr *ipc.Error
		if !errors.As(err, &rerr) || rerr.Code != ipc.CodeFrameLimit {
			return nil, fmt.Errorf("超限块应回 %d,实际 %v", ipc.CodeFrameLimit, err)
		}
		return map[string]any{"refused": true}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out struct {
		Refused bool `json:"refused"`
	}
	if err := a.CallStream(ctx, "big", nil, nil, &out); err != nil || !out.Refused {
		t.Fatalf("超限块处理不对: err=%v out=%+v", err, out)
	}
}

// TestStreamHandlerErrorAfterChunks 守住「块之后 handler 报错」:
// 已发的块照常消费,最终错误码透传。
func TestStreamHandlerErrorAfterChunks(t *testing.T) {
	a, b := connPair(t)
	b.HandleStream("fail-mid", func(_ context.Context, _ ipc.Request, s *ipc.StreamSender) (any, error) {
		_ = s.Send(map[string]any{"n": 1})
		_ = s.Send(map[string]any{"n": 2})
		return nil, ipc.NewError(ipc.CodeUnauthorized, "中途拒绝")
	})
	seen := 0
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := a.CallStream(ctx, "fail-mid", nil, func(c ipc.Chunk) error { seen++; return nil }, nil)
	var rerr *ipc.Error
	if !errors.As(err, &rerr) || rerr.Code != ipc.CodeUnauthorized || seen != 2 {
		t.Fatalf("中途错误处理不对: err=%v seen=%d", err, seen)
	}
}
