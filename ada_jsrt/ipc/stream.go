// 本文件是 ipc 的流式扩展(stream/1):在 JSON-RPC 2.0 之上给一次请求加
// 「有序增量块 + 最终结果」,并用信用窗口做背压、用原始字节分帧传大载荷。
//
// 为什么不另起协议:旧对端必须能继续用普通 Call。协商是两层的——
//   - 能力层:宿主握手时互报 CapStream/CapBinary(见 mmnode/initialize);
//     没报能力的对端,调用方根本不该发起流式调用,退回普通 Call;
//   - 请求层:流式请求在帧里带 stream 字段显式 opt-in。旧对端忽略这个
//     未知字段、只回最终结果;新对端收到不带 stream 的普通请求时,
//     handler 的增量块被丢弃、只回最终结果。两条旧路径都不破。
//
// 线格式(全部是通知帧,方法名 $/ 前缀保留给本包):
//
//	请求      {id, method, params, stream:{window:16, binary:true}}
//	JSON 块   {method:"$/stream", params:{id, seq, data:<任意 JSON>}}
//	二进制块  {method:"$/stream", params:{id, seq, binary:N}}\n<N 字节原始数据>\n
//	确认      {method:"$/stream/ack", params:{id, seq, credit:1}}
//	取消      {method:"$/stream/cancel", params:{id}}
//	最终      {id, result|error}(与普通响应同形,在所有块之后)
//
// 背压是信用制的:请求带初始窗口(块数),发送方每发一块扣一信用,
// 接收方消费完一块才 ack 回一信用。慢消费者不 ack,发送方就在窗口处
// 停住——两端都不无限缓冲:发送方阻塞在 Send,接收方队列容量=窗口+1。
//
// 二进制块不走 base64:帧头一行 JSON 声明字节数,随后是原始字节加一个
// 换行。单块上限 DefaultChunkBytes,大载荷由 SendBytes 自动切分,所以
// 总量再大也不撞单行上限(8 MiB),也没有 base64 的 33% 膨胀。代价是
// 二进制帧只许发给协商过 binary 的对端——旧对端会把原始字节当 JSON 行
// 解析,所以发送方在未协商时直接报错,绝不偷偷发。
package ipc

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
)

// 能力名:宿主握手时互报,本包只定义词汇,不做握手本身。
const (
	// CapStream 表示对端懂 $/stream 增量块与信用背压。
	CapStream = "stream/1"
	// CapBinary 表示对端懂二进制原始字节分帧(需要 CapStream 先成立)。
	CapBinary = "binary/1"
)

// 内部通知方法名。$/ 前缀是本包保留的,业务 handler 不许用它注册
// (注册了也永远收不到:读循环先拦截)。
const (
	MethodStream       = "$/stream"
	MethodStreamAck    = "$/stream/ack"
	MethodStreamCancel = "$/stream/cancel"
)

// 流式限额。它们是安全边界,不是性能参数:窗口与块大小共同决定
// 一条流最多在途多少字节(窗口 × 块上限),畸形对端撑不爆内存。
const (
	// DefaultStreamWindow 是默认信用窗口(块数)。
	DefaultStreamWindow = 16
	// MaxStreamWindow 是窗口上限;请求里给得再大也钳到这里。
	MaxStreamWindow = 1024
	// DefaultChunkBytes 是单块载荷上限(JSON 数据或二进制原始字节)。
	DefaultChunkBytes = 64 << 10
	// MaxBinaryChunk 是接收方接受的单帧二进制声明上限;超过视为协议
	// 破坏并断开连接(无法安全重同步:不知道该跳过多少字节才可信)。
	MaxBinaryChunk = 1 << 20
)

// StreamRequest 是请求帧里的 stream 字段:调用方显式 opt-in 增量块。
type StreamRequest struct {
	// Window 是初始信用窗口(块数);<=0 取 DefaultStreamWindow。
	Window int `json:"window,omitempty"`
	// Binary 表示调用方能收原始字节分帧;false 时 SendBytes 报错。
	Binary bool `json:"binary,omitempty"`
}

// Chunk 是一块增量:Data(JSON)与 Binary(原始字节)恰有一个非空。
// Seq 从 1 起严格递增,接收方据此校验顺序;Binary 是独占副本。
type Chunk struct {
	Seq    uint64
	Data   json.RawMessage
	Binary []byte
}

// StreamHandler 处理一次可流式请求:sender 发增量块,返回值是最终结果。
//
// 约定:最终结果必须自包含完整结论——旧对端用普通 Call 调进来时增量块
// 被丢弃,它只能拿到最终结果。进度/token 这类增量是给新对端的加速,
// 不是唯一数据源。sender 的 Send 在信用耗尽时阻塞,ctx 取消时返回错误;
// handler 应把 Send 的错误当取消信号尽快收尾。
type StreamHandler func(ctx context.Context, req Request, sender *StreamSender) (any, error)

// StreamOption 配置一次 CallStream。
type StreamOption func(*streamOptions)

type streamOptions struct {
	window int
	binary bool
}

// WithStreamWindow 设置信用窗口(块数,钳到 [1, MaxStreamWindow])。
// 窗口越大在途缓冲越多:慢消费者场景用小窗口,高吞吐二进制用大窗口。
func WithStreamWindow(n int) StreamOption { return func(o *streamOptions) { o.window = n } }

// WithoutBinary 声明本次调用不收二进制分帧;对端 SendBytes 会报错。
// 给只想收 JSON 进度块、且不信任对端发原始字节的调用方用。
func WithoutBinary() StreamOption { return func(o *streamOptions) { o.binary = false } }

// clampWindow 把窗口钳进合法区间;<=0 是「没给」,取默认。
func clampWindow(n int) int {
	if n <= 0 {
		return DefaultStreamWindow
	}
	if n > MaxStreamWindow {
		return MaxStreamWindow
	}
	return n
}

// chunkBytes 是本连接的单块上限:单行上限更小时随之缩小,
// 保证 JSON 块帧本身不撞行上限(二进制帧头很小,不受此限,但同规矩)。
func (c *Conn) chunkBytes() int {
	n := DefaultChunkBytes
	if c.opt.maxLine > 0 && c.opt.maxLine/2 < n {
		n = c.opt.maxLine / 2
	}
	if n < 1 {
		n = 1
	}
	return n
}

// streamParams 是 $/stream / ack / cancel 三种通知共用的参数形状。
type streamParams struct {
	ID     json.RawMessage `json:"id"`
	Seq    uint64          `json:"seq,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`
	Binary int             `json:"binary,omitempty"`
	Credit int             `json:"credit,omitempty"`
}

// StreamSender 是 StreamHandler 的发送端。并发安全:多 goroutine 同时
// Send 会串行化,块序以拿到发送锁的顺序为准;SendBytes 的多块保持连续。
type StreamSender struct {
	conn     *Conn
	id       json.RawMessage
	ctx      context.Context
	enabled  bool // 请求带了 stream opt-in;false 时所有发送被丢弃
	binaryOK bool

	sendMu    sync.Mutex
	credit    chan struct{} // 信用令牌;ack 往里放,Send 往外取
	seq       uint64
	closed    bool
	closeMu   sync.Mutex
	done      chan struct{} // close 时关闭:唤醒阻塞在信用上的 Send
	closeOnce sync.Once
}

// Enabled 报告本次请求是否协商了流式。false 表示对端是旧路径
// (普通 Call):增量块会被丢弃,handler 可据此跳过昂贵的增量计算,
// 但最终结果仍必须完整。
func (s *StreamSender) Enabled() bool { return s.enabled }

// Send 发一块 JSON 增量(进度、token 等)。信用耗尽时阻塞,直到对端
// ack、ctx 取消或连接关闭。单块超过块上限返回 CodeFrameLimit:
// 大载荷请用 SendBytes 切分,或自己把 JSON 切成多块。
func (s *StreamSender) Send(v any) error {
	raw, err := Marshal(v)
	if err != nil {
		return fmt.Errorf("ipc: 增量块编码失败: %w", err)
	}
	if raw == nil {
		raw = json.RawMessage("null")
	}
	return s.SendRaw(raw)
}

// SendRaw 发一块已编码的 JSON 增量;语义同 Send。
func (s *StreamSender) SendRaw(data json.RawMessage) error {
	if len(data) == 0 || !json.Valid(data) {
		return NewError(CodeInvalidParams, "增量块不是合法 JSON")
	}
	if len(data) > s.conn.chunkBytes() {
		return NewError(CodeFrameLimit,
			fmt.Sprintf("增量块 %d 字节超过块上限 %d,请切分或用 SendBytes", len(data), s.conn.chunkBytes()))
	}
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	return s.sendLocked(streamParams{Data: data}, nil)
}

// SendBytes 发一段原始字节,自动切成不超过块上限的二进制帧逐块发送,
// 每块各扣一信用。总量不限(9 MiB、900 MiB 都行),在途量由窗口封顶。
// 对端未协商 binary 时报错且一字节不发——原始字节发给旧对端会把
// 它的行解析打乱,宁可明示失败。
func (s *StreamSender) SendBytes(b []byte) error {
	if s.enabled && !s.binaryOK {
		return NewError(CodeUnauthorized, "对端未协商 "+CapBinary+",不能发二进制块")
	}
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if len(b) == 0 {
		// 空载荷也要有一块,否则接收方分不清「发了空的」与「没发」。
		return s.sendLocked(streamParams{Binary: 0}, []byte{})
	}
	chunk := s.conn.chunkBytes()
	for len(b) > 0 {
		n := chunk
		if n > len(b) {
			n = len(b)
		}
		if err := s.sendLocked(streamParams{Binary: n}, b[:n]); err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

// sendLocked 是发送的唯一落点:扣信用 → 编帧 → 落线。调用方持 sendMu。
func (s *StreamSender) sendLocked(p streamParams, payload []byte) error {
	if !s.enabled {
		return nil // 旧路径:增量丢弃,最终结果照常回(见 StreamHandler 约定)
	}
	s.closeMu.Lock()
	closed := s.closed
	s.closeMu.Unlock()
	if closed {
		return NewError(CodeCanceled, "流已结束,不能再发增量块")
	}
	// 背压点:没信用就停在这里。ctx 取消(对端 cancel/超时/断连)立刻醒。
	select {
	case <-s.credit:
	case <-s.done:
		return NewError(CodeCanceled, "流已结束,增量块未发出")
	case <-s.ctx.Done():
		return NewError(CodeCanceled, "请求已取消,增量块未发出")
	case <-s.conn.done:
		return io.EOF
	}
	s.seq++
	p.ID = s.id
	p.Seq = s.seq
	raw, err := Marshal(p)
	if err != nil {
		return fmt.Errorf("ipc: 增量帧编码失败: %w", err)
	}
	msg := Message{JSONRPC: Version, Method: MethodStream, Params: raw}
	if payload == nil {
		return s.conn.write(msg)
	}
	return s.conn.writeBinaryFrame(msg, payload)
}

// addCredit 收 ack:放回信用令牌。令牌通道容量=窗口上限,
// 畸形对端狂发 ack 也只会把通道填满,不会撑爆内存或虚增窗口。
func (s *StreamSender) addCredit(n int) {
	for i := 0; i < n; i++ {
		select {
		case s.credit <- struct{}{}:
		default:
			return
		}
	}
}

// close 在 handler 返回后封口:之后 Send 明示失败,不静默丢块。
func (s *StreamSender) close() {
	s.closeOnce.Do(func() {
		s.closeMu.Lock()
		s.closed = true
		s.closeMu.Unlock()
		close(s.done)
	})
}

// streamEvent 是接收队列里的一项:一块增量,或最终响应。
// 同一队列保证「块先于最终结果被消费」不需要额外同步。
type streamEvent struct {
	chunk *Chunk
	resp  *Message
}

// streamCall 是接收侧的一条在途流。
type streamCall struct {
	events chan streamEvent
}

// CallStream 发起流式请求:onChunk 按序同步消费增量块(它慢,发送方就
// 被信用窗口按住),最终结果解码进 result。onChunk 可为 nil(块直接丢弃
// 并 ack)。对端是旧 handler/旧实现时没有增量块,只有最终结果——
// 与普通 Call 等价,不报错。ctx 取消会发 $/stream/cancel 通知对端
// 放弃该请求(handler 的 ctx 随之取消),本端立刻返回 ctx 错误;
// onChunk 返回错误同样取消对端并原样返回该错误。
func (c *Conn) CallStream(ctx context.Context, method string, params any,
	onChunk func(Chunk) error, result any, opts ...StreamOption) error {
	return c.CallStreamID(ctx, fmt.Sprintf("c-%d", c.seq.Add(1)), method, params, onChunk, result, opts...)
}

// CallStreamID 是 CallStream 的显式 id 版本:调用方自己定 id,
// 才能把 id 交给对端用于带外取消(如 mmnode/cancel)。
func (c *Conn) CallStreamID(ctx context.Context, id, method string, params any,
	onChunk func(Chunk) error, result any, opts ...StreamOption) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	o := streamOptions{window: DefaultStreamWindow, binary: true}
	for _, fn := range opts {
		fn(&o)
	}
	o.window = clampWindow(o.window)
	raw, err := Marshal(params)
	if err != nil {
		return fmt.Errorf("ipc: 参数编码失败: %w", err)
	}
	rawID, err := json.Marshal(id)
	if err != nil {
		return fmt.Errorf("ipc: id 编码失败: %w", err)
	}
	key := string(rawID)
	sc := &streamCall{events: make(chan streamEvent, o.window+1)}
	c.mu.Lock()
	if _, dup := c.streams[key]; dup {
		c.mu.Unlock()
		return fmt.Errorf("ipc: 流式请求 id 重复: %s", id)
	}
	if _, dup := c.pending[key]; dup {
		c.mu.Unlock()
		return fmt.Errorf("ipc: 请求 id 重复: %s", id)
	}
	c.streams[key] = sc
	c.mu.Unlock()
	remove := func() {
		c.mu.Lock()
		delete(c.streams, key)
		c.mu.Unlock()
	}
	msg := Message{
		JSONRPC: Version, ID: rawID, Method: method, Params: raw,
		Stream: &StreamRequest{Window: o.window, Binary: o.binary},
	}
	if werr := c.write(msg); werr != nil {
		remove()
		return werr
	}
	var expectSeq uint64 = 1
	for {
		select {
		case ev := <-sc.events:
			if ev.chunk != nil {
				if ev.chunk.Seq != expectSeq {
					remove()
					c.cancelRemoteStream(rawID)
					return NewError(CodeFrameLimit,
						fmt.Sprintf("增量块序号不连续: 期望 %d,收到 %d", expectSeq, ev.chunk.Seq))
				}
				expectSeq++
				if onChunk != nil {
					if cerr := onChunk(*ev.chunk); cerr != nil {
						remove()
						c.cancelRemoteStream(rawID)
						return cerr
					}
				}
				// 消费完才 ack:这就是背压的全部机制。ack 写失败说明
				// 连接已坏,最终响应也等不到了,直接失败比干等好。
				if aerr := c.notifyStream(MethodStreamAck,
					streamParams{ID: rawID, Seq: ev.chunk.Seq, Credit: 1}); aerr != nil {
					remove()
					return aerr
				}
				continue
			}
			remove()
			resp := ev.resp
			if resp.Error != nil {
				return resp.Error
			}
			if result != nil && len(resp.Result) > 0 {
				if uerr := json.Unmarshal(resp.Result, result); uerr != nil {
					return fmt.Errorf("ipc: 结果解码失败: %w", uerr)
				}
			}
			return nil
		case <-ctx.Done():
			remove()
			c.cancelRemoteStream(rawID)
			return ctx.Err()
		case <-c.done:
			remove()
			return c.errOrClosed()
		}
	}
}

// cancelRemoteStream 通知对端放弃该请求:协作式,对端可能已跑完(静默)。
// 用 WithoutCancel:调用方 ctx 已取消,但取消帧本身必须能发出去。
func (c *Conn) cancelRemoteStream(rawID json.RawMessage) {
	_ = c.notifyStream(MethodStreamCancel, streamParams{ID: rawID})
}

// notifyStream 发一条内部流通知(ack/cancel)。不走 Notify:
// 它不需要调用方 ctx,且参数形状是本包私有的。
func (c *Conn) notifyStream(method string, p streamParams) error {
	raw, err := Marshal(p)
	if err != nil {
		return err
	}
	return c.write(Message{JSONRPC: Version, Method: method, Params: raw})
}

// handleStreamFrame 处理入站 $/stream 块(读循环调用,binary 载荷已读出)。
// 未知/已取消的 id 直接丢弃:取消与在途块赛跑是正常现象,不是协议错误。
// 队列满说明对端无视信用窗口——断开连接,因为继续收等于替它无限缓冲。
func (c *Conn) handleStreamFrame(p streamParams, payload []byte) {
	c.mu.Lock()
	sc := c.streams[string(p.ID)]
	c.mu.Unlock()
	if sc == nil {
		return
	}
	chunk := &Chunk{Seq: p.Seq, Data: p.Data, Binary: payload}
	select {
	case sc.events <- streamEvent{chunk: chunk}:
	default:
		c.fail(NewError(CodeFrameLimit, "对端无视信用窗口,增量块溢出"))
	}
}

// handleStreamAck 处理入站 ack:给对应 sender 放回信用。
func (c *Conn) handleStreamAck(p streamParams) {
	c.mu.Lock()
	s := c.senders[string(p.ID)]
	c.mu.Unlock()
	if s != nil && p.Credit > 0 {
		s.addCredit(p.Credit)
	}
}

// handleStreamCancel 处理入站取消:取消该请求的 handler ctx。
// 普通(非流式)请求同样注册了取消函数,所以旧路径的 Call 取消
// 也能传播到对端 handler——旧对端收到不认识的通知只会丢弃,不受影响。
func (c *Conn) handleStreamCancel(p streamParams) {
	c.mu.Lock()
	cancel := c.inflight[string(p.ID)]
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}
