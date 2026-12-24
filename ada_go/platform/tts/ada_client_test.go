package tts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSynthesizeAdaClient(t *testing.T) {
	var gotPath, gotAuth, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3fake-mp3"))
	}))
	defer srv.Close()

	dir := t.TempDir()
	path, err := Synthesize(context.Background(), Config{
		Provider: ProviderAda,
		BaseURL:  srv.URL,
		APIKey:   "relay-token",
		Model:    "edge",
		Voice:    "zh-CN-XiaoxiaoNeural",
	}, "**你好**，世界", dir)
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	if gotPath != "/v1/audio/speech" || gotAuth != "Bearer relay-token" {
		t.Fatalf("请求路径或鉴权异常: path=%q auth=%q", gotPath, gotAuth)
	}
	var payload map[string]string
	if err := json.Unmarshal([]byte(gotBody), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["input"] != "你好，世界" || payload["model"] != "edge" || payload["voice"] != "zh-CN-XiaoxiaoNeural" {
		t.Fatalf("请求体异常: %s", gotBody)
	}
	if filepath.Ext(path) != ".mp3" {
		t.Fatalf("期望 mp3 扩展名，实际 %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "ID3fake-mp3" {
		t.Fatalf("音频内容异常: %q %v", data, err)
	}
}

func TestSynthesizeAdaErrors(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		body     string
		wantCode string
	}{
		{"令牌错误", http.StatusUnauthorized, `{"error":{"code":"unauthorized","message":"令牌不正确"}}`, CodeConfigMissing},
		{"审核拒绝", http.StatusUnprocessableEntity, `{"error":{"code":"ContentRejected","message":"审核拒绝"}}`, CodeContentRejected},
		{"上游失败", http.StatusBadGateway, `{"error":{"code":"SpeakFailed","message":"Edge 失败"}}`, CodeSpeakFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			_, err := Synthesize(context.Background(), Config{
				Provider: ProviderAda, BaseURL: srv.URL, APIKey: "tok",
			}, "你好", t.TempDir())
			var te *Error
			if !errors.As(err, &te) || te.Code != tc.wantCode {
				t.Fatalf("期望错误码 %s，实际 %v", tc.wantCode, err)
			}
			if strings.TrimSpace(te.Message) == "" {
				t.Fatal("错误信息为空")
			}
		})
	}
}

// 联调验证：ADA_LIVE_TTS=1 ADA_TTS_URL=http://... ADA_TTS_TOKEN=... go test -run TestLiveAggregatedTTS
func TestLiveAggregatedTTS(t *testing.T) {
	url := os.Getenv("ADA_TTS_URL")
	token := os.Getenv("ADA_TTS_TOKEN")
	if os.Getenv("ADA_LIVE_TTS") != "1" || url == "" || token == "" {
		t.Skip("set ADA_LIVE_TTS=1 ADA_TTS_URL ADA_TTS_TOKEN to run")
	}
	p, err := Synthesize(context.Background(), Config{
		Provider: ProviderAda, BaseURL: url, APIKey: token,
	}, fmt.Sprintf("你好，这是A哒聚合语音服务的联调测试 %d。", time.Now().UnixNano()), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(p)
	if err != nil || info.Size() < 1000 {
		t.Fatalf("音频文件异常: %v %v", info, err)
	}
	t.Logf("生成音频: %s (%d bytes)", p, info.Size())
}
