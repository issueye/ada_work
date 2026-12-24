// 本文件是 ipc 的连接层:读循环、请求派发、在途请求表与关闭语义。
//
// 一个连接只有一条读循环 goroutine,写由互斥锁保护;派发不阻塞读循环
// (每个请求一个 goroutine),所以长请求不会堵住同一连接上的其它帧。
package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// options 是连接参数;只由 Option 设置。
type options struct {
	maxLine        int
	notificationFn func(Message)
}

// Option 配置连接。
type Option func(*options)

// WithMaxLine 设置单行消息上限;<=0 表示不限制(不推荐,畸形对端能把内存吃光)。
func WithMaxLine(n int) Option { return func(o *options) { o.maxLine = n } }

// WithNotificationHandler 设置入站通知观察器。
//
// 观察器只做观察:通知仍会照常分发给已注册的 Handler,不会被观察器吞掉。
// 它给宿主一个「看见所有通知」的入口(日志、审计),而不是拦截点。
func WithNotificationHandler(fn func(Message)) Option {
	return func(o *options) { o.notificationFn = fn }
}

// Conn 是双向 JSON-RPC 连接。
type Conn struct {
	rw  io.ReadWriteCloser
	br  *bufio.Reader
	opt options

	writeMu  sync.Mutex
	mu       sync.Mutex
	handlers map[string]*handlerEntry
	pending  map[string]chan Message
	// streams 是接收侧在途流(CallStream),senders 是发送侧在途流
	// (StreamHandler 的 sender),inflight 是入站请求的取消函数表:
	// $/stream/cancel 靠它把取消传播进 handler 的 ctx。
	streams  map[string]*streamCall
	senders  map[string]*StreamSender
	inflight map[string]context.CancelFunc

	// dispCount 追踪进行中的 dispatch;读侧结束时先排空,再关闭连接,
	// 避免丢响应。不用 sync.WaitGroup:Drain 的 Wait 会与读循环的 Add
	// 并发,计数为零时这正是 WaitGroup 明令禁止的竞态(race 可复现)。
	dispMu    sync.Mutex
	dispCond  *sync.Cond
	dispCount int

	done      chan struct{}
	closeOnce sync.Once
	cancel    context.CancelFunc
	ctx       context.Context
	errMu     sync.Mutex
	err       error
	seq       atomic.Uint64
}

// New 创建连接并启动读循环;ctx 取消会关闭连接。
//
// 入站方法的 handler 使用连接作用域的 ctx:连接关闭(对端断开、读写失败、
// 调用方取消)会一并取消 handler,长任务不会变成孤儿。
func New(ctx context.Context, rw io.ReadWriteCloser, opts ...Option) *Conn {
	o := options{maxLine: DefaultMaxLine}
	for _, fn := range opts {
		fn(&o)
	}
	connCtx, cancel := context.WithCancel(ctx)
	c := &Conn{
		rw: rw, br: bufio.NewReader(rw), opt: o, ctx: connCtx, cancel: cancel,
		handlers: make(map[string]*handlerEntry), pending: make(map[string]chan Message),
		streams: make(map[string]*streamCall), senders: make(map[string]*StreamSender),
		inflight: make(map[string]context.CancelFunc),
		done:     make(chan struct{}),
	}
	c.dispCond = sync.NewCond(&c.dispMu)
	go c.readLoop()
	go func() {
		select {
		case <-ctx.Done():
			c.Close()
		case <-c.done:
		}
	}()
	return c
}

// handlerEntry 是一个方法的注册:普通与流式二选一,后注册的覆盖先注册的。
type handlerEntry struct {
	plain  Handler
	stream StreamHandler
}

// Handle 注册普通方法;返回的函数用于注销。旧 handler 不受流式扩展
// 影响:对端用 CallStream 调进来也只是拿到最终结果、没有增量块。
func (c *Conn) Handle(method string, h Handler) func() {
	return c.register(method, &handlerEntry{plain: h})
}

// HandleStream 注册流式方法:handler 可经 sender 发增量块(见 stream.go)。
// 对端用普通 Call 调进来时增量块被丢弃,只回最终结果——旧对端不破。
func (c *Conn) HandleStream(method string, h StreamHandler) func() {
	return c.register(method, &handlerEntry{stream: h})
}

func (c *Conn) register(method string, e *handlerEntry) func() {
	c.mu.Lock()
	c.handlers[method] = e
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		if c.handlers[method] == e {
			delete(c.handlers, method)
		}
		c.mu.Unlock()
	}
}

// Call 发起请求并等待响应;result 为 nil 表示不关心结果。
func (c *Conn) Call(ctx context.Context, method string, params, result any) error {
	return c.CallID(ctx, fmt.Sprintf("c-%d", c.seq.Add(1)), method, params, result)
}

// CallID 是 Call 的显式 id 版本:调用方自己定 id,才能把 id 交给对端用于取消。
//
// id 必须是字符串:JSON-RPC 允许数字 id,但调用方自己的坐标用字符串更稳
// (数字会在 JS 的 number 里丢精度,长期跑下来迟早撞上)。
func (c *Conn) CallID(ctx context.Context, id, method string, params, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, err := Marshal(params)
	if err != nil {
		return fmt.Errorf("ipc: 参数编码失败: %w", err)
	}
	rawID, err := json.Marshal(id)
	if err != nil {
		return fmt.Errorf("ipc: id 编码失败: %w", err)
	}
	msg := Message{JSONRPC: Version, ID: rawID, Method: method, Params: raw}
	ch := make(chan Message, 1)
	key := string(rawID)
	c.mu.Lock()
	c.pending[key] = ch
	c.mu.Unlock()
	if werr := c.write(msg); werr != nil {
		c.mu.Lock()
		delete(c.pending, key)
		c.mu.Unlock()
		return werr
	}
	select {
	case resp := <-ch:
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
		c.mu.Lock()
		delete(c.pending, key)
		c.mu.Unlock()
		// 取消传播到对端 handler 的 ctx;旧对端不认识这条通知,丢弃即可。
		c.cancelRemoteStream(rawID)
		return ctx.Err()
	case <-c.ctx.Done():
		return c.errOrClosed()
	case <-c.done:
		return c.errOrClosed()
	}
}

// Notify 发送无 id 通知(不等响应,但写失败仍会返回)。
func (c *Conn) Notify(ctx context.Context, method string, params any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, err := Marshal(params)
	if err != nil {
		return fmt.Errorf("ipc: 参数编码失败: %w", err)
	}
	return c.write(Message{JSONRPC: Version, Method: method, Params: raw})
}

// Close 关闭连接;可重复调用。
func (c *Conn) Close() error {
	c.closeOnce.Do(func() {
		c.cancel()
		close(c.done)
		_ = c.rw.Close()
	})
	return nil
}

// Drain 等在途 dispatch 写完响应,上限 grace。宿主在致命错误后收尾前调用:
// 直接 Close 会抢在响应帧写出之前关掉通道,对端只看到 EOF 而不是错误码。
func (c *Conn) Drain(grace time.Duration) {
	done := make(chan struct{})
	go func() {
		c.waitDispatch()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(grace):
	}
}

// Done 在连接关闭(对端断开、读写失败或显式 Close)后关闭,供宿主等待通道结束。
func (c *Conn) Done() <-chan struct{} { return c.done }

// Context 返回连接作用域 ctx:连接关闭时取消。
func (c *Conn) Context() context.Context { return c.ctx }

// Err 返回连接关闭的原因;未关闭或没有错误时为 nil。
func (c *Conn) Err() error {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	return c.err
}

func (c *Conn) errOrClosed() error {
	if err := c.Err(); err != nil {
		return err
	}
	return io.EOF
}

func (c *Conn) fail(err error) {
	c.errMu.Lock()
	if c.err == nil {
		c.err = err
	}
	c.errMu.Unlock()
	c.Close()
}

// drainOnReadEnd 读侧结束(EOF/读错误)时:先取消连接 ctx 解除在途 Call 的阻塞,
// 等 in-flight dispatch 写完响应,再关闭连接;避免对端关闭输入后抢在响应写出前
// 关闭输出、丢掉最后一条响应。
func (c *Conn) drainOnReadEnd(err error) {
	c.cancel()
	c.waitDispatch()
	c.fail(err)
}

func (c *Conn) write(msg Message) error {
	b, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("ipc: 编码消息失败: %w", err)
	}
	if c.opt.maxLine > 0 && len(b)+1 > c.opt.maxLine {
		return NewError(CodeFrameLimit, fmt.Sprintf("消息 %d 字节超过上限 %d", len(b)+1, c.opt.maxLine))
	}
	return c.writeRaw(b)
}

// writeRaw 是唯一的落点:调用方负责已经检查过行上限。
//
// 关闭后写失败返回 io.EOF:对端已经走了,调用方据此提前失败,而不是等到超时。
func (c *Conn) writeRaw(b []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	select {
	case <-c.done:
		return io.EOF
	default:
	}
	_, err := c.rw.Write(append(b, '\n'))
	return err
}

// writeBinaryFrame 写二进制块:帧头一行 JSON + 原始字节 + 换行,
// 三段在同一把写锁内落线,不与其它帧交错。原始字节不计入单行上限
// (这正是它存在的意义),但单块大小由发送方钳在块上限内。
func (c *Conn) writeBinaryFrame(msg Message, payload []byte) error {
	b, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("ipc: 编码消息失败: %w", err)
	}
	if c.opt.maxLine > 0 && len(b)+1 > c.opt.maxLine {
		return NewError(CodeFrameLimit, fmt.Sprintf("帧头 %d 字节超过上限 %d", len(b)+1, c.opt.maxLine))
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	select {
	case <-c.done:
		return io.EOF
	default:
	}
	if _, err := c.rw.Write(append(b, '\n')); err != nil {
		return err
	}
	if _, err := c.rw.Write(payload); err != nil {
		return err
	}
	_, err = c.rw.Write([]byte{'\n'})
	return err
}

// writeDiag 发一条诊断帧(id 可以是 null):它**必须**能出去。
//
// 为什么不走 write 的上限检查:diagnostic 帧本身只有几十字节,如果连它都被 maxLine
// 拒绝,对端就永远等不到超限通知 —— 通道看起来还活着,却再也收不到响应。
// 文案按 rune 截断,避免一条极长的错误把「诊断」变成新的超限源。
func (c *Conn) writeDiag(id json.RawMessage, code int, text string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	if runes := []rune(text); len(runes) > 120 {
		text = string(runes[:120]) + "…"
	}
	b, err := json.Marshal(Message{JSONRPC: Version, ID: id, Error: NewError(code, text)})
	if err != nil {
		return
	}
	_ = c.writeRaw(b)
}

func (c *Conn) readLoop() {
	for {
		line, tooLong, err := readLine(c.br, c.opt.maxLine)
		if err != nil {
			c.drainOnReadEnd(err)
			return
		}
		if tooLong {
			c.writeDiag(nil, CodeFrameLimit, fmt.Sprintf("单行超过上限 %d 字节,已丢弃", c.opt.maxLine))
			continue
		}
		if len(line) == 0 {
			continue
		}
		var msg Message
		if uerr := json.Unmarshal(line, &msg); uerr != nil {
			c.writeDiag(nil, CodeParseError, "解析失败: "+uerr.Error())
			continue
		}
		if msg.JSONRPC != Version {
			c.writeDiag(nil, CodeVersionMismatch, fmt.Sprintf("协议版本必须是 %q", Version))
			continue
		}
		// 流式内部帧先拦截:它们不进业务 handler,也不进通知观察器。
		// 二进制块的原始载荷必须在这里读掉,否则下一行解析全乱——
		// 即使这条流已被取消,载荷也要读完丢弃,保持帧同步。
		if msg.Method == MethodStream || msg.Method == MethodStreamAck || msg.Method == MethodStreamCancel {
			var sp streamParams
			if uerr := json.Unmarshal(msg.Params, &sp); uerr != nil {
				c.writeDiag(nil, CodeParseError, "流式帧参数解析失败: "+uerr.Error())
				continue
			}
			var payload []byte
			if msg.Method == MethodStream && sp.Binary > 0 {
				if sp.Binary > MaxBinaryChunk {
					c.fail(NewError(CodeFrameLimit,
						fmt.Sprintf("二进制块声明 %d 字节超过上限 %d,连接不可信", sp.Binary, MaxBinaryChunk)))
					return
				}
				payload = make([]byte, sp.Binary)
				if _, rerr := io.ReadFull(c.br, payload); rerr != nil {
					c.drainOnReadEnd(rerr)
					return
				}
				// 载荷后恰有一个换行分隔;读掉它,下一帧从行首开始。
				if b, rerr := c.br.ReadByte(); rerr != nil {
					c.drainOnReadEnd(rerr)
					return
				} else if b != '\n' {
					c.fail(NewError(CodeParseError, "二进制块后缺少换行分隔"))
					return
				}
			} else if msg.Method == MethodStream && sp.Binary == 0 && sp.Data == nil {
				payload = []byte{} // 空二进制块:与「没有数据」区分
			}
			switch msg.Method {
			case MethodStream:
				c.handleStreamFrame(sp, payload)
			case MethodStreamAck:
				c.handleStreamAck(sp)
			case MethodStreamCancel:
				c.handleStreamCancel(sp)
			}
			continue
		}
		switch {
		case msg.IsResponse():
			c.mu.Lock()
			key := string(msg.ID)
			ch := c.pending[key]
			delete(c.pending, key)
			sc := c.streams[key]
			c.mu.Unlock()
			if ch != nil {
				ch <- msg
			} else if sc != nil {
				// 最终响应进同一队列,排在所有增量块之后。
				resp := msg
				select {
				case sc.events <- streamEvent{resp: &resp}:
				default:
					c.fail(NewError(CodeFrameLimit, "对端无视信用窗口,响应溢出"))
					return
				}
			}
		case msg.IsRequest():
			c.dispatchStart()
			go c.dispatch(msg, true)
		case msg.IsNotification():
			if c.opt.notificationFn != nil {
				c.opt.notificationFn(msg)
			}
			c.dispatchStart()
			go c.dispatch(msg, false)
		default:
			c.writeDiag(nil, CodeInvalidRequest, "既不是请求也不是响应")
		}
	}
}

// dispatchStart/dispatchDone/waitDispatch 是 dispatch 计数的三件套。
func (c *Conn) dispatchStart() {
	c.dispMu.Lock()
	c.dispCount++
	c.dispMu.Unlock()
}

func (c *Conn) dispatchDone() {
	c.dispMu.Lock()
	c.dispCount--
	if c.dispCount == 0 {
		c.dispCond.Broadcast()
	}
	c.dispMu.Unlock()
}

func (c *Conn) waitDispatch() {
	c.dispMu.Lock()
	for c.dispCount > 0 {
		c.dispCond.Wait()
	}
	c.dispMu.Unlock()
}

func (c *Conn) dispatch(msg Message, reply bool) {
	defer c.dispatchDone()
	c.mu.Lock()
	entry := c.handlers[msg.Method]
	c.mu.Unlock()
	if entry == nil {
		if reply {
			c.writeErrorFor(msg.ID, CodeMethodNotFound, "方法不存在: "+msg.Method)
		}
		return
	}
	// 每请求一个可取消 ctx:连接关闭或对端 $/stream/cancel 都能停它。
	// 通知没有 id、无从取消,直接用连接 ctx。
	ctx := c.ctx
	if reply {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(c.ctx)
		key := string(msg.ID)
		c.mu.Lock()
		c.inflight[key] = cancel
		c.mu.Unlock()
		defer func() {
			c.mu.Lock()
			delete(c.inflight, key)
			c.mu.Unlock()
			cancel()
		}()
	}
	req := Request{ID: msg.ID, Method: msg.Method, Params: msg.Params}
	var out any
	var err error
	if entry.stream != nil {
		sender := &StreamSender{conn: c, id: msg.ID, ctx: ctx, done: make(chan struct{})}
		if reply && msg.Stream != nil {
			sender.enabled = true
			sender.binaryOK = msg.Stream.Binary
			window := clampWindow(msg.Stream.Window)
			sender.credit = make(chan struct{}, MaxStreamWindow)
			for i := 0; i < window; i++ {
				sender.credit <- struct{}{}
			}
			key := string(msg.ID)
			c.mu.Lock()
			c.senders[key] = sender
			c.mu.Unlock()
			defer func() {
				c.mu.Lock()
				delete(c.senders, key)
				c.mu.Unlock()
			}()
		}
		out, err = entry.stream(ctx, req, sender)
		sender.close()
	} else {
		out, err = entry.plain(ctx, req)
	}
	if !reply {
		return
	}
	resp := Message{JSONRPC: Version, ID: msg.ID}
	if err != nil {
		var rerr *Error
		if errors.As(err, &rerr) {
			resp.Error = rerr
		} else {
			// 非结构化错误只给通用文案:内部错误文本不该越过进程边界。
			resp.Error = NewError(CodeInternalError, "内部错误")
		}
	} else {
		b, merr := Marshal(out)
		if merr != nil {
			resp.Error = NewError(CodeInternalError, "结果编码失败")
		} else {
			if b == nil {
				// 成功但无返回值:必须显式写 "result": null,
				// 否则响应既不是 result 也不是 error,对端会判为非法消息。
				b = json.RawMessage("null")
			}
			resp.Result = b
		}
	}
	if werr := c.write(resp); werr != nil {
		var rerr *Error
		if errors.As(werr, &rerr) && rerr.Code == CodeFrameLimit {
			// 响应超限:回一条诊断帧而不是关连接 —— 关掉会让对端以为通道崩了,
			// 而真正的原因只是「这次结果太大」。
			c.writeDiag(msg.ID, CodeFrameLimit, "响应超过上限")
			return
		}
		c.fail(werr)
	}
}

// writeErrorFor 回复带 id 的错误:同样走诊断路径,不被 maxLine 吞掉。
func (c *Conn) writeErrorFor(id json.RawMessage, code int, text string) {
	c.writeDiag(id, code, text)
}

// readLine 读一整行;超限时丢弃这一行并返回 tooLong(连接继续可用)。
//
// 返回的 line 已去掉行尾 CR/LF;空行(含只有空白)返回空切片,由调用方跳过。
func readLine(br *bufio.Reader, max int) (line []byte, tooLong bool, err error) {
	for {
		part, rerr := br.ReadSlice('\n')
		if max > 0 && len(line)+len(part) > max {
			tooLong = true
		}
		if !tooLong {
			line = append(line, part...)
		}
		switch {
		case rerr == nil:
			// 读到行尾,本行结束。
			if tooLong {
				return nil, true, nil
			}
			// 去掉行尾 CR/LF(容忍 \r\n)。
			for len(line) > 0 && (line[len(line)-1] == '\n' || line[len(line)-1] == '\r') {
				line = line[:len(line)-1]
			}
			return line, false, nil
		case errors.Is(rerr, bufio.ErrBufferFull):
			// 缓冲区满但还没到换行:继续读同一行的下一段(超限时只丢不存)。
			continue
		default:
			return nil, false, rerr
		}
	}
}
