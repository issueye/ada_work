package tts

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestWSSendMaskedAndReceiveFragmentedWithPing(t *testing.T) {
	// 用真实回环 TCP 而非无缓冲 net.Pipe：客户端回 pong 帧不会被对端未读阻塞。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	serverErr := make(chan error, 1)
	go func() {
		c2, err := ln.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer c2.Close()
		// 读客户端 hello 帧并验掩码
		h := make([]byte, 2)
		if _, err := io.ReadFull(c2, h); err != nil {
			serverErr <- err
			return
		}
		n := int(h[1] & 0x7f)
		mask := make([]byte, 4)
		_, _ = io.ReadFull(c2, mask)
		body := make([]byte, n)
		_, _ = io.ReadFull(c2, body)
		for i := range body {
			body[i] ^= mask[i%4]
		}
		if string(body) != "hello" {
			serverErr <- io.ErrUnexpectedEOF
			return
		}
		writeRawFrame(c2, 0x1, false, []byte("你")) // 分片起始
		writeRawFrame(c2, 0x9, true, []byte("pi")) // ping
		writeRawFrame(c2, 0x0, true, []byte("好"))  // 分片终帧
		// 读客户端回的 pong
		_ = c2.SetReadDeadline(time.Now().Add(2 * time.Second))
		ph := make([]byte, 2)
		if _, err := io.ReadFull(c2, ph); err != nil {
			serverErr <- err
			return
		}
		pm := make([]byte, 4)
		_, _ = io.ReadFull(c2, pm)
		pb := make([]byte, int(ph[1]&0x7f))
		_, _ = io.ReadFull(c2, pb)
		for i := range pb {
			pb[i] ^= pm[i%4]
		}
		if (ph[0]&0x0f) != 0xa || string(pb) != "pi" {
			serverErr <- io.ErrClosedPipe
			return
		}
		serverErr <- nil
	}()

	c1, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Close()
	cli := &wsClient{conn: c1, r: bufio.NewReader(c1)}
	if err := cli.WriteText("hello"); err != nil {
		t.Fatal(err)
	}
	_ = cli.SetReadDeadline(time.Now().Add(3 * time.Second))
	op, payload, err := cli.readMessage(1024)
	if err != nil {
		t.Fatal(err)
	}
	if op != 0x1 || string(payload) != "你好" {
		t.Fatalf("分片重组结果 = op %d %q", op, payload)
	}
	if err := <-serverErr; err != nil {
		t.Fatalf("服务端断言失败: %v", err)
	}
}

func writeRawFrame(c net.Conn, opcode byte, fin bool, payload []byte) {
	h := []byte{opcode}
	if fin {
		h[0] |= 0x80
	}
	n := len(payload)
	if n < 126 {
		h = append(h, byte(n))
	} else {
		var ext [2]byte
		binary.BigEndian.PutUint16(ext[:], uint16(n))
		h = append(h, 126, ext[0], ext[1])
	}
	_, _ = c.Write(append(h, payload...))
}

func TestEdgeHelpersAndChunking(t *testing.T) {
	got := edgeFullVoice("zh-CN-XiaoxiaoNeural")
	want := "Microsoft Server Speech Text to Speech Voice (zh-CN, XiaoxiaoNeural)"
	if got != want {
		t.Fatalf("音色全称 = %q, 期望 %q", got, want)
	}
	if !strings.HasSuffix(edgeFullVoice("zh-HK-HiuMaanNeural"), "(zh-HK, HiuMaanNeural)") {
		t.Fatalf("zh-HK 音色格式错: %s", edgeFullVoice("zh-HK-HiuMaanNeural"))
	}
	long := strings.Repeat("这是一句很长的话，用来测试按字节切分。第二句继续。", 120)
	chunks := splitUTF8Chunks(long, 2000)
	if len(chunks) < 2 {
		t.Fatal("长文本应被切成多块")
	}
	for i, ch := range chunks {
		if len(ch) > 2000 {
			t.Errorf("第 %d 块超过 2000 字节: %d", i, len(ch))
		}
	}
	if got := edgeRateString(1.25); got != "+25%" {
		t.Fatalf("语速格式化 = %q", got)
	}
}
