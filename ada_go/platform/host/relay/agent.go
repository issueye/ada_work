package relay

import (
	"context"
	"io"
	"time"
)

// AgentOptions 是电脑端中继连接循环的设置。
type AgentOptions struct {
	Addr  string
	Room  string
	Token string
	Logf  func(format string, args ...any)
}

// RunAgent 让电脑端持续连到中继并服务 RPC，直到 ctx 取消或被中继拒绝。
//
// serve 在每次注册成功后调用一次，参数是已去掉握手帧的连接；serve 返回或连接断开后
// 按 1s→2s→…→15s 退避重连。令牌错误/参数非法等明确拒绝直接返回错误，不再重试。
func RunAgent(ctx context.Context, opts AgentOptions, serve func(io.ReadWriteCloser) error) error {
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	target, err := NormalizeAddr(opts.Addr)
	if err != nil {
		return err
	}
	room := opts.Room
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return nil
		}
		ep, err := DialAgent(ctx, target, room, opts.Token)
		if err != nil {
			if IsRejected(err) {
				return err
			}
			if ctx.Err() != nil {
				return nil
			}
			logf("连接中继失败: %v，%s 后重试", err, backoff)
			if !sleepCtx(ctx, backoff) {
				return nil
			}
			if backoff < 15*time.Second {
				backoff *= 2
				if backoff > 15*time.Second {
					backoff = 15 * time.Second
				}
			}
			continue
		}
		logf("已连接中继，房间 %s 上线", room)
		backoff = time.Second
		// serve 阻塞读连接；ctx 取消时先关连接把它唤醒，再等它收尾。
		serveDone := make(chan error, 1)
		go func() { serveDone <- serve(ep) }()
		select {
		case err = <-serveDone:
		case <-ctx.Done():
			_ = ep.Close()
			<-serveDone
			return nil
		}
		_ = ep.Close()
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			logf("RPC 服务中断: %v，准备重连", err)
		} else {
			logf("与会话端连接结束，等待手机端重新接入")
		}
		if !sleepCtx(ctx, time.Second) {
			return nil
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
