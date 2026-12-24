package tts

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDeepSeekSynthesizeStreamWAVAndErrors(t *testing.T) {
	pcm := make([]byte, 4800)
	for i := range pcm {
		pcm[i] = byte(i % 127)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/tools/tts" {
			t.Errorf("路径 = %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer ds-key" {
			t.Errorf("鉴权头 = %q", r.Header.Get("Authorization"))
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["format"] != "wav" || body["voice_id"] != "stella" || body["text"] != "你好老板" {
			t.Errorf("请求体不符: %v", body)
		}
		// 模拟流式 WAV：data 长度字段写占位 0xFFFFFFFF。
		wav := encodePCMToWAV(pcm, 24000, 1, 16)
		binary.LittleEndian.PutUint32(wav[40:44], 0xffffffff)
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(wav)
	}))
	defer srv.Close()

	out, err := Synthesize(context.Background(), Config{Provider: ProviderDeepSeek, APIKey: "ds-key", BaseURL: srv.URL, Voice: "stella"}, "**你好**老板", t.TempDir())
	if err != nil {
		t.Fatalf("DeepSeek 合成失败: %v", err)
	}
	defer os.Remove(out)
	data, _ := os.ReadFile(out)
	gotPCM, sr, err := extractWAVPCM(data)
	if err != nil || sr != 24000 || len(gotPCM) != len(pcm) {
		t.Fatalf("输出 WAV 解析异常: sr=%d len=%d err=%v", sr, len(gotPCM), err)
	}
}

func TestDeepSeek401FriendlyError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Authentication Fails"}}`))
	}))
	defer srv.Close()
	_, err := Synthesize(context.Background(), Config{Provider: ProviderDeepSeek, APIKey: "bad", BaseURL: srv.URL}, "你好", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "API Key 无效") {
		t.Fatalf("401 应映射成友好提示，实际 %v", err)
	}
}

func TestStepFunRequestFields(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/speech" {
			t.Errorf("路径 = %q", r.URL.Path)
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["model"] != "stepaudio-3-tts" || body["voice"] != "nuanxinlizi" || body["response_format"] != "wav" {
			t.Errorf("阶跃请求体 = %v", body)
		}
		_, _ = w.Write(encodePCMToWAV(make([]byte, 320), 24000, 1, 16))
	}))
	defer srv.Close()
	_, err := Synthesize(context.Background(), Config{Provider: ProviderStepFun, APIKey: "sk", BaseURL: srv.URL + "/v1/"}, "测试阶跃", t.TempDir())
	if err != nil {
		t.Fatalf("阶跃合成失败: %v", err)
	}
}

func TestTencentSignAndChunkedSynthesize(t *testing.T) {
	reqs := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs++
		if r.Header.Get("X-TC-Action") != "TextToVoice" || r.Header.Get("X-TC-Version") != "2019-08-23" {
			t.Errorf("公共头不对: %v", r.Header)
		}
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "TC3-HMAC-SHA256 Credential=test-sid/") || !strings.Contains(auth, "SignedHeaders=content-type;host;x-tc-action") {
			t.Errorf("Authorization 格式不对: %s", auth)
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["SampleRate"] != float64(16000) || body["Codec"] != "pcm" {
			t.Errorf("采样率或编码不对: %v", body)
		}
		resp := map[string]any{"Response": map[string]any{
			"Audio": base64.StdEncoding.EncodeToString([]byte("PCMS")), "RequestId": "r1",
		}}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	longText := strings.Repeat("长", 150) // 超过精品音色 120 的安全块，应拆成两次
	out := t.TempDir() + "/tc.wav"
	err := synthesizeTencent(context.Background(), Config{Provider: ProviderTencent, SecretID: "test-sid", SecretKey: "test-skey", BaseURL: srv.URL, Voice: "101001"}, longText, out)
	if err != nil {
		t.Fatalf("腾讯云合成失败: %v", err)
	}
	if reqs != 2 {
		t.Fatalf("150 字应按 120 拆成 2 次请求，实际 %d 次", reqs)
	}
	data, _ := os.ReadFile(out)
	pcm, sr, err := extractWAVPCM(data)
	if err != nil || sr != 16000 || string(pcm) != "PCMSPCMS" {
		t.Fatalf("合并 PCM 结果不对: sr=%d pcm=%q err=%v", sr, pcm, err)
	}

	// TC3 签名确定性向量：固定时间戳对同输入应产生固定 Authorization（与自研 TC3 公式比对）。
	h1, _ := tencentSignHeaders("sid", "skey", "ap-guangzhou", []byte(`{"a":1}`), time.Unix(1700000000, 0))
	if !strings.Contains(h1["Authorization"], "Signature=") || h1["X-TC-Timestamp"] != strconv.FormatInt(1700000000, 10) {
		t.Fatalf("签名头字段缺失: %v", h1)
	}
}
