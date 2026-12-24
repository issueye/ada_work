package tts

// Edge TTS（微软 Edge「大声朗读」在线服务）纯 Go 客户端：WebSocket + SSML，
// 接收 MP3 音频分片写入本地文件，交给安卓 MediaPlayer 播放。免费免 Key，需联网。

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	edgeOutputFormat  = "audio-24khz-48kbitrate-mono-mp3"
	edgeMaxChunkBytes = 2000 // 单次 SSML 文本 UTF-8 字节上限（保守于协议 4096）
)

func edgeMUID() string {
	// 32 位大写 hex（与 uuid hex 同形，参考 edge-tts generate_muid）。
	const hexDigits = "0123456789ABCDEF"
	var b [16]byte
	_, _ = rand.Read(b[:])
	out := make([]byte, 32)
	for i, v := range b {
		out[i*2] = hexDigits[v>>4]
		out[i*2+1] = hexDigits[v&0xf]
	}
	return string(out)
}

func edgeConnectID() string {
	const hexDigits = "0123456789abcdef"
	var b [16]byte
	_, _ = rand.Read(b[:])
	// 设置 RFC4122 v4 位，保持与 Python uuid4().hex 同格式。
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	out := make([]byte, 32)
	for i, v := range b {
		out[i*2] = hexDigits[v>>4]
		out[i*2+1] = hexDigits[v&0xf]
	}
	return string(out)
}

func edgeDateString(t time.Time) string {
	return t.UTC().Format("Mon Jan 02 2006 15:04:05") + " GMT+0000 (Coordinated Universal Time)"
}

// edgeFullVoice 把 zh-CN-XiaoxiaoNeural 归一成微软要求的完整音色名；已是完整名则原样保留。
func edgeFullVoice(voice string) string {
	voice = strings.TrimSpace(voice)
	if voice == "" {
		return "Microsoft Server Speech Text to Speech Voice (zh-CN, XiaoxiaoNeural)"
	}
	if strings.HasPrefix(voice, "Microsoft Server Speech") {
		return voice
	}
	// 参照 edge-tts config.py：lang-region-nameNeural，region 后 name 若仍带 - 则把前缀并入 region。
	i := strings.IndexByte(voice, '-')
	if i <= 0 {
		return voice
	}
	j := strings.IndexByte(voice[i+1:], '-')
	if j < 0 {
		return voice
	}
	j += i + 1
	lang, region, name := voice[:i], voice[i+1:j], voice[j+1:]
	if strings.HasSuffix(strings.ToLower(name), "neural") && strings.Contains(name, "-") {
		h := strings.IndexByte(name, '-')
		region = region + "-" + name[:h]
		name = name[h+1:]
	}
	return "Microsoft Server Speech Text to Speech Voice (" + lang + "-" + region + ", " + name + ")"
}

func edgeEscapeXML(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}

func edgeRateString(speed float64) string {
	pct := int(speed*100+0.5) - 100
	if pct >= 0 {
		return fmt.Sprintf("+%d%%", pct)
	}
	return fmt.Sprintf("%d%%", pct)
}

// synthesizeEdgeMP3 合成一段文本到 MP3 文件（内部按需按字节切分多段拼接）。
// 语速在原生 MediaPlayer 端统一变速播放，因此 Edge rate 固定 +0%。
func synthesizeEdgeMP3(ctx context.Context, voice, text, outPath string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return &Error{Code: CodeSpeakFailed, Message: "没有可朗读的文本"}
	}
	chunks := splitUTF8Chunks(text, edgeMaxChunkBytes)
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		_ = f.Close()
		if !ok {
			_ = os.Remove(outPath) // 失败时清掉残文件，不留半截音频
		}
	}()
	fullVoice := edgeFullVoice(voice)
	for _, chunk := range chunks {
		if err := ctx.Err(); err != nil {
			return err
		}
		// 记录本段起始偏移：网络中断重试前回滚已写入的半截音频，避免同句播两遍。
		pos, _ := f.Seek(0, io.SeekCurrent)
		var lastErr error
		const maxAttempts = 4
		for attempt := 1; attempt <= maxAttempts; attempt++ {
			if attempt > 1 {
				_ = f.Truncate(pos)
				_, _ = f.Seek(pos, io.SeekStart)
				timer := time.NewTimer(time.Duration(attempt-1) * 400 * time.Millisecond)
				select {
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				case <-timer.C:
				}
			}
			lastErr = edgeChunkSynth(ctx, fullVoice, chunk, f)
			if lastErr == nil {
				break
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !isEdgeNetworkErr(lastErr) {
				break
			}
		}
		if lastErr != nil {
			if isEdgeNetworkErr(lastErr) {
				return &Error{Code: CodeSpeakFailed, Message: "Edge 语音连接被当前网络中断（已自动重试仍失败），请稍后重试；若持续出现请检查聚合服务主机到语音上游的连通性"}
			}
			msg := lastErr.Error()
			if strings.Contains(msg, "HTTP 403") {
				return &Error{Code: CodeSpeakFailed, Message: "Edge 语音服务暂时拒绝了请求（HTTP 403，可能触发限流），请稍后再试"}
			}
			return &Error{Code: CodeSpeakFailed, Message: "Edge TTS 合成失败：" + msg}
		}
	}
	if st, serr := f.Stat(); serr != nil || st.Size() == 0 {
		return &Error{Code: CodeSpeakFailed, Message: "Edge TTS 未返回音频数据"}
	}
	ok = true
	return nil
}

// edgeChunkSynth 可在测试中替换以验证重试与文件回滚。
var edgeChunkSynth = edgeSynthChunk

// isEdgeNetworkErr 判断是否为可换连接重试的网络层错误（重置、断流 EOF、超时等）。
func isEdgeNetworkErr(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED) ||
		errors.Is(err, syscall.EPIPE) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, kw := range []string{
		"connection reset by peer", "software caused connection abort",
		"connection timed out", "i/o timeout", "tls handshake timeout",
		"unexpected eof", "eof", "broken pipe", "server closed idle connection",
	} {
		if strings.Contains(msg, kw) {
			return true
		}
	}
	return false
}

// edgeSynthChunk 通过一条 WebSocket 会话合成一个分片并追加 MP3 帧到 w。
func edgeSynthChunk(ctx context.Context, fullVoice, text string, w io.Writer) error {
	const wsTimeout = 15 * time.Second
	var skew float64
	var ws *wsClient
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		q := url.Values{}
		q.Set("TrustedClientToken", gecTrustedClientToken)
		q.Set("ConnectionId", edgeConnectID())
		q.Set("Sec-MS-GEC", secMSGECToken(skew))
		q.Set("Sec-MS-GEC-Version", gecSecMSVersion)
		headers := map[string]string{
			"User-Agent":       "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/" + gecChromiumMajor + ".0.0.0 Safari/537.36 Edg/" + gecChromiumMajor + ".0.0.0",
			"Accept-Encoding":  "identity",
			"Accept-Language":  "zh-CN,zh;q=0.9,en;q=0.8",
			"Pragma":           "no-cache",
			"Cache-Control":    "no-cache",
			"Origin":           "chrome-extension://jdiccldimpdaibmpdkjnbmckianbfold",
			"Cookie":           "muid=" + edgeMUID() + ";",
			"Sec-CH-UA-Mobile": "?0",
		}
		var status int
		var hdrs http.Header
		ws, status, hdrs, err = dialWS(ctx, gecWSEndpoint+"?"+q.Encode(), headers, wsTimeout)
		if err == nil {
			break
		}
		if status == 403 && attempt == 0 && hdrs != nil {
			// 设备时间不准时微软返回 403，用响应 Date 头校准一次再重试。
			if s, ok := clockSkewFromDateHeader(hdrs.Get("Date")); ok {
				skew = s
				continue
			}
		}
		if status == 403 {
			return errors.New("微软服务拒绝了连接（HTTP 403，可能限流或网络限制）")
		}
		return fmt.Errorf("连接语音服务失败: %w", err)
	}
	if ws == nil {
		return errors.New("连接语音服务失败")
	}
	defer ws.Close()

	// 取消上下文时立即关掉 socket，打断阻塞的 Read。
	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = ws.conn.Close()
		case <-stopWatch:
		}
	}()
	defer close(stopWatch)

	cfgMsg := "X-Timestamp:" + edgeDateString(time.Now()) + "\r\n" +
		"Content-Type:application/json; charset=utf-8\r\n" +
		"Path:speech.config\r\n\r\n" +
		`{"context":{"synthesis":{"audio":{"metadataoptions":{"sentenceBoundaryEnabled":"false","wordBoundaryEnabled":"false"},"outputFormat":"` + edgeOutputFormat + `"}}}}` + "\r\n"
	if err := ws.WriteText(cfgMsg); err != nil {
		return err
	}
	ssml := "<speak version='1.0' xmlns='http://www.w3.org/2001/10/synthesis' xml:lang='en-US'>" +
		"<voice name='" + edgeEscapeXML(fullVoice) + "'>" +
		"<prosody pitch='+0Hz' rate='+0%' volume='+0%'>" + edgeEscapeXML(text) + "</prosody></voice></speak>"
	ssmlMsg := fmt.Sprintf("X-RequestId:%s\r\nContent-Type:application/ssml+xml\r\nX-Timestamp:%sZ\r\nPath:ssml\r\n\r\n%s",
		edgeConnectID(), edgeDateString(time.Now()), ssml)
	if err := ws.WriteText(ssmlMsg); err != nil {
		return err
	}

	turnEnded := false
	gotAudio := false
	for !turnEnded {
		if deadline, ok := ctx.Deadline(); ok {
			_ = ws.SetReadDeadline(minTime(deadline, time.Now().Add(20*time.Second)))
		} else {
			_ = ws.SetReadDeadline(time.Now().Add(20 * time.Second))
		}
		op, data, err := ws.readMessage(32 << 20)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("读取音频流中断: %w", err)
		}
		if op == 0x2 { // binary
			if len(data) < 2 {
				continue
			}
			hl := int(binary.BigEndian.Uint16(data[:2]))
			if 2+hl > len(data) {
				continue
			}
			hdr := string(data[2 : 2+hl])
			payload := data[2+hl:]
			if strings.Contains(hdr, "Path:audio") && len(payload) > 0 {
				if _, err := w.Write(payload); err != nil {
					return err
				}
				gotAudio = true
			}
		} else if op == 0x1 { // text
			txt := string(data)
			if hasHeaderPath(txt, "turn.end") {
				turnEnded = true
			}
		}
	}
	if !gotAudio {
		return errors.New("Edge 服务端未返回可朗读音频（文本可能被过滤）")
	}
	return nil
}

func hasHeaderPath(textMsg, want string) bool {
	for _, line := range strings.Split(textMsg, "\r\n") {
		if line == "Path:"+want {
			return true
		}
	}
	return false
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// splitUTF8Chunks 按 UTF-8 字节上限切分文本，优先在标点/空格后断句，不切断多字节汉字。
func splitUTF8Chunks(text string, maxBytes int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if len(text) <= maxBytes {
		return []string{text}
	}
	var out []string
	rest := text
	for len(rest) > maxBytes {
		limit := maxBytes
		for limit > 0 && !utf8.RuneStart(rest[limit]) {
			limit--
		}
		cut := limit
		if idx := strings.LastIndexAny(rest[:limit], "\n 。！？；，.!?"); idx >= maxBytes/2 {
			_, w := utf8.DecodeRuneInString(rest[idx:])
			cut = idx + w
		}
		if chunk := strings.TrimSpace(rest[:cut]); chunk != "" {
			out = append(out, chunk)
		}
		rest = strings.TrimSpace(rest[cut:])
	}
	if rest != "" {
		out = append(out, rest)
	}
	return out
}
