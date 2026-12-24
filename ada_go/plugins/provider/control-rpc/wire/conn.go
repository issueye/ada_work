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
type RequestHandler func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error)

// EventHandler 处理对端发来的事件帧。
type EventHandler func(ev string, payload json.RawMessage)

// Conn 是一条线格式连接。零值不可用,用 NewConn 构造。
type Conn struct {
	ctx context.Context
	r   *bufio.Reader
	w   io.Writer

	wmu sync.Mutex // 保证一帧一行、不被并发写交织

	mu      sync.Mutex
	pending map[string]chan *Message
	onReq   RequestHandler
	onEvent EventHandler

	nextID    atomic.Uint64
	done      chan struct{}
	closeOnce sync.Once
	err       error
}

// NewConn 在 r/w 上建立连接。r 与 w 可以是同一对象(stdio)也可以分开(管道)。
func NewConn(ctx context.Context, r io.Reader, w io.Writer) *Conn {
	return &Conn{
		ctx:     ctx,
		r:       bufio.NewReaderSize(r, 8<<10),
		w:       w,
		pending: make(map[string]chan *Message),
		done:    make(chan struct{}),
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

// Close 关闭连接并唤醒所有等待中的请求;可重复调用。
func (c *Conn) Close() error {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		for id, ch := range c.pending {
			delete(c.pending, id)
			select {
			case ch <- nil:
			default:
			}
		}
		c.mu.Unlock()
		close(c.done)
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

// dispatch 按帧类型分派:响应唤醒等待方,事件交回调,请求交 handler。
func (c *Conn) dispatch(m *Message) {
	switch {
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
	res, err := h(c.ctx, m.M, m.P)
	if err != nil {
		_ = c.ReplyError(m.ID, codeOf(err), err.Error())
		return
	}
	_ = c.ReplyRaw(m.ID, res)
}

// Request 发一条请求并等待响应。对端返回错误响应时,错误码原样保留(seamerr)。
func (c *Conn) Request(ctx context.Context, method string, params any) (json.RawMessage, error) {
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
