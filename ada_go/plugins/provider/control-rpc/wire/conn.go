package wire

// 一条分行 JSON 的双向连接:读循环、请求/响应配对、事件投递与关闭传播。
//
// 它只负责「把帧送到对端并等回包」,不做方法分发(分发在 endpoint.go);
// 客户端与服务端共用同一份实现,两个角色只是谁先发请求的区别。

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"io"
	"sync"
	"sync/atomic"

	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// ErrLineTooLong 是单行超过上限时的错误码。
const ErrLineTooLong = seamerr.ErrLimit

// 请求处理函数:由服务端角色设置。返回值是已经编码好的 JSON 原文。
// ctx 是单请求上下文:对端发来 cancel 帧、或本连接 Close 时取消;
// 长操作 handler 必须尊重它,否则取消只是对端本地放弃等待。
type RequestHandler func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error)

// EventHandler 处理对端发来的事件帧。
type EventHandler func(ev string, payload json.RawMessage)

// Conn 是一条线格式连接。零值不可用,用 NewConn 构造。
type Conn struct {
	ctx context.Context
	r   *bufio.Reader
	w   io.Writer

	wmu sync.Mutex // 保证一帧一行、不被并发写交织

	mu       sync.Mutex
	pending  map[string]chan *Message
	inflight map[string]*inflightReq // 服务端在途请求:id → 单请求取消
	onReq    RequestHandler
	onEvent  EventHandler

	nextID    atomic.Uint64
	done      chan struct{}
	closeOnce sync.Once
	err       error
}

// inflightReq 是一条服务端在途请求的取消句柄;用指针身份区分同 id 的
// 先后两条请求,注销时只删自己那条。
type inflightReq struct{ cancel context.CancelFunc }

// NewConn 在 r/w 上建立连接。r 与 w 可以是同一对象(stdio)也可以分开(管道)。
// ctx 是连接根上下文:它取消时全部在途 handler 的 ctx 随之取消。
func NewConn(ctx context.Context, r io.Reader, w io.Writer) *Conn {
	return &Conn{
		ctx:      ctx,
		r:        bufio.NewReaderSize(r, 8<<10),
		w:        w,
		pending:  make(map[string]chan *Message),
		inflight: make(map[string]*inflightReq),
		done:     make(chan struct{}),
	}
}

// Done 在连接关闭(对端结束、出错或 Close)时关闭。
func (c *Conn) Done() <-chan struct{} { return c.done }

// Err 返回读循环结束的原因;正常关闭时返回 nil。
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Close 关闭连接、唤醒所有等待中的请求并取消全部在途 handler;可重复调用。
func (c *Conn) Close() error {
	c.closeOnce.Do(func() {
		// 先关 done 再收割:此后登记的 handler 能从 done 看出连接已关并自取消,
		// 不会漏在收割名单之外。
		close(c.done)
		c.mu.Lock()
		pending := c.pending
		c.pending = make(map[string]chan *Message)
		inflight := c.inflight
		c.inflight = make(map[string]*inflightReq)
		c.mu.Unlock()
		for _, ch := range pending {
			select {
			case ch <- nil:
			default:
			}
		}
		for _, req := range inflight {
			req.cancel()
		}
	})
	return nil
}

// SetRequestHandler 设置服务端分发函数;必须在 Serve 之前调用。
func (c *Conn) SetRequestHandler(h RequestHandler) {
	c.mu.Lock()
	c.onReq = h
	c.mu.Unlock()
}

// SetEventHandler 设置事件回调。
func (c *Conn) SetEventHandler(h EventHandler) {
	c.mu.Lock()
	c.onEvent = h
	c.mu.Unlock()
}

// Serve 读循环,直到对端关闭或连接被关闭。它不返回业务错误:
// 业务错误会以错误响应帧发出;这里只返回读循环本身的终止原因。
func (c *Conn) Serve() error {
	defer c.Close()
	for {
		line, err := c.readLine()
		if err != nil {
			if err == io.EOF || isClosed(err) {
				return nil
			}
			c.setErr(err)
			return err
		}
		if len(line) == 0 {
			continue // 空行不是帧:容忍写入方的多余换行
		}
		m, err := Decode(line)
		if err != nil {
			c.setErr(err)
			return err
		}
		c.dispatch(m)
	}
}

func (c *Conn) readLine() ([]byte, error) {
	var buf []byte
	for {
		chunk, err := c.r.ReadSlice('\n')
		buf = append(buf, chunk...)
		if len(buf) > MaxLine+1 {
			return nil, seamerr.New(ErrLineTooLong, "control-rpc", fmt.Sprintf("单行超过上限 %d 字节", MaxLine), false)
		}
		switch err {
		case nil:
			return trimEOL(buf), nil
		case bufio.ErrBufferFull:
			continue
		default:
			if err == io.EOF && len(buf) > 0 {
				return trimEOL(buf), nil
			}
			return nil, err
		}
	}
}

func trimEOL(b []byte) []byte {
	return bytes.TrimRight(b, "\r\n")
}

// dispatch 按帧类型分派:响应唤醒等待方,事件交回调,请求交 handler,
// 取消帧取消对应在途 handler 的 ctx(目标已完成/不存在则静默忽略)。
func (c *Conn) dispatch(m *Message) {
	switch {
	case m.IsCancel():
		c.mu.Lock()
		req := c.inflight[m.X]
		c.mu.Unlock()
		if req != nil {
			req.cancel()
		}
	case m.IsResponse():
		c.mu.Lock()
		ch := c.pending[m.ID]
		delete(c.pending, m.ID)
		c.mu.Unlock()
		if ch != nil {
			select {
			case ch <- m:
			default:
			}
		}
	case m.IsEvent():
		c.mu.Lock()
		h := c.onEvent
		c.mu.Unlock()
		if h != nil {
			h(m.EV, m.P)
		}
	case m.IsRequest():
		c.mu.Lock()
		h := c.onReq
		c.mu.Unlock()
		if h == nil {
			_ = c.ReplyError(m.ID, string(seamerr.ErrUnimplemented), "服务端没有注册方法分发")
			return
		}
		go c.handleRequest(m, h)
	}
}

func (c *Conn) handleRequest(m *Message, h RequestHandler) {
	// 单请求 ctx:父是连接根 ctx,cancel 帧与 Close 都能单独取消这一条。
	ctx, cancel := context.WithCancel(c.ctx)
	req := &inflightReq{cancel: cancel}
	c.mu.Lock()
	c.inflight[m.ID] = req
	c.mu.Unlock()
	select {
	case <-c.done: // 登记时连接已关(Close 收割名单之外):自取消,不让 handler 干等
		cancel()
	default:
	}
	defer func() {
		c.mu.Lock()
		if c.inflight[m.ID] == req {
			delete(c.inflight, m.ID)
		}
		c.mu.Unlock()
		cancel()
	}()
	res, err := h(ctx, m.M, m.P)
	if err != nil {
		_ = c.ReplyError(m.ID, codeOf(err), err.Error())
		return
	}
	_ = c.ReplyRaw(m.ID, res)
}

// Request 发一条请求并等待响应。对端返回错误响应时,错误码原样保留(seamerr)。
// ctx 取消时先给对端发 cancel 帧再本地放弃:对端 handler 的 ctx 随之取消,
// 它迟到的响应会因 pending 已注销被丢弃。
func (c *Conn) Request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, seamerr.Wrap(seamerr.ErrCanceled, "control-rpc", "请求被取消", err)
	}
	id := fmt.Sprintf("c-%d", c.nextID.Add(1))
	ch := make(chan *Message, 1)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()
	line, err := Request(id, method, params)
	if err != nil {
		c.forget(id)
		return nil, err
	}
	if err := c.writeLine(line); err != nil {
		c.forget(id)
		return nil, err
	}
	select {
	case m := <-ch:
		if m == nil {
			if err := c.Err(); err != nil {
				return nil, err
			}
			return nil, seamerr.New(seamerr.ErrCanceled, "control-rpc", "连接已关闭", true)
		}
		if m.E != nil {
			return nil, seamerr.New(seamerr.Code(m.E.Code), "control-rpc", m.E.Msg, false)
		}
		return m.R, nil
	case <-ctx.Done():
		c.sendCancel(id)
		c.forget(id)
		return nil, seamerr.Wrap(seamerr.ErrCanceled, "control-rpc", "请求被取消", ctx.Err())
	case <-c.done:
		c.forget(id)
		return nil, seamerr.New(seamerr.ErrCanceled, "control-rpc", "连接已关闭", true)
	}
}

// Reply 发送成功响应,result 会被编码成 JSON 放进 r。
func (c *Conn) Reply(id string, result any) error {
	line, err := Response(id, result)
	if err != nil {
		return err
	}
	return c.writeLine(line)
}

// ReplyRaw 直接写已编码的 JSON 结果(控制层返回的就是 json.RawMessage,不应二次编码)。
func (c *Conn) ReplyRaw(id string, raw json.RawMessage) error {
	m := &Message{V: Version, ID: id, R: raw}
	line, err := Encode(m)
	if err != nil {
		return err
	}
	return c.writeLine(line)
}

// ReplyError 发送错误响应;code 用 seamerr 的字符串码,不用数字码。
func (c *Conn) ReplyError(id, code, msg string) error {
	line := Failure(id, code, msg)
	return c.writeLine(line)
}

// Emit 发送一条事件帧(单向,无 id)。
func (c *Conn) Emit(ev string, payload any) error {
	line, err := Event(ev, payload)
	if err != nil {
		return err
	}
	return c.writeLine(line)
}

func (c *Conn) writeLine(line []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if _, err := c.w.Write(append(line, '\n')); err != nil {
		c.setErr(err)
		return seamerr.Wrap(seamerr.ErrUnavailable, "control-rpc", "写帧失败", err)
	}
	return nil
}

// sendCancel 尽力而为地发一条取消帧;连接已关或写失败都不再报错——
// 调用方本来就在放弃这条请求,取消不到对端也只是回到旧的本地放弃语义。
func (c *Conn) sendCancel(id string) {
	select {
	case <-c.done:
		return
	default:
	}
	if line, err := Cancel(id); err == nil {
		_ = c.writeLine(line)
	}
}

func (c *Conn) forget(id string) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func (c *Conn) setErr(err error) {
	c.mu.Lock()
	if c.err == nil {
		c.err = err
	}
	c.mu.Unlock()
	c.Close()
}

// codeOf 把错误映射成跨进程错误码:seam/kernel 的码原样过线,其它一律 EINTERNAL。
func codeOf(err error) string {
	if err == nil {
		return string(seamerr.ErrInternal)
	}
	var se *seamerr.Error
	if errors.As(err, &se) {
		return string(se.Code)
	}
	var ke *contract.Error
	if errors.As(err, &ke) {
		return string(ke.Code)
	}
	return string(seamerr.ErrInternal)
}

func isClosed(err error) bool {
	return errors.Is(err, io.ErrClosedPipe) || errors.Is(err, io.EOF)
}
