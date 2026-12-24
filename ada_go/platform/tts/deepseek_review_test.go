package tts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSanitizeTTSReviewTextStripsInvisibleAndEmoji(t *testing.T) {
	in := "老板，\u200b成都\uFEFF明天\uFE0F 🌤️ 🇨🇳 \u00ad天气。"
	got := sanitizeTTSReviewText(in)
	if strings.Contains(got, "\u200b") || strings.Contains(got, "\uFEFF") || strings.Contains(got, "🌤") || strings.Contains(got, "🇨🇳") || strings.Contains(got, "\uFE0F") {
		t.Fatalf("隐形/符号字符未清除: %q", got)
	}
	if !strings.Contains(got, "成都") || !strings.Contains(got, "天气。") {
		t.Fatalf("正常文字被误删: %q", got)
	}
}

func TestDeepSeekReviewRetriesSanitizedText(t *testing.T) {
	wav := encodePCMToWAV([]byte{0, 1, 2, 3, 4, 5, 6, 7}, 24000, 1, 16)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		txt, _ := body["text"].(string)
		if strings.Contains(txt, "\u200b") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Content Exists Risk (request_id: abc)","type":"invalid_request_error"}}`))
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(wav)
	}))
	defer srv.Close()

	out := filepath.Join(t.TempDir(), "ok.wav")
	err := synthesizeDeepSeek(context.Background(), Config{Provider: ProviderDeepSeek, APIKey: "k", BaseURL: srv.URL, Voice: "stella"}, "成都\u200b明天天气晴。", out)
	if err != nil {
		t.Fatalf("清洗不可见字符后应成功: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("应请求 2 次（首次审核拒绝+清洗后重试），实际 %d", calls.Load())
	}
	if st, err := os.Stat(out); err != nil || st.Size() == 0 {
		t.Fatalf("输出音频无效: %v", err)
	}
}

func TestDeepSeekPersistentReviewReturnsContentRejectedCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"Content Exists Risk (request_id: abc)","type":"invalid_request_error"}}`))
	}))
	defer srv.Close()

	out := filepath.Join(t.TempDir(), "rej.wav")
	err := synthesizeDeepSeek(context.Background(), Config{Provider: ProviderDeepSeek, APIKey: "k", BaseURL: srv.URL, Voice: "海星"}, "正常天气文本", out)
	var te *Error
	if !errors.As(err, &te) || te.Code != CodeContentRejected {
		t.Fatalf("持续审核拒绝应返回 CodeContentRejected: %v", err)
	}
	if _, serr := os.Stat(out); !os.IsNotExist(serr) {
		t.Fatalf("失败不应留下音频文件: %v", serr)
	}
}

func TestDeepSeekNonReview400PreservesServerReason(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"param voice_id: value 海星 is not supported"}}`))
	}))
	defer srv.Close()

	err := synthesizeDeepSeek(context.Background(), Config{Provider: ProviderDeepSeek, APIKey: "k", BaseURL: srv.URL, Voice: "stella"}, "你好", filepath.Join(t.TempDir(), "x.wav"))
	if err == nil || !strings.Contains(err.Error(), "voice_id") || strings.Contains(err.Error(), "文本内容不合法或未通过审核") {
		t.Fatalf("非审核类 400 应透传服务端真实原因: %v", err)
	}
}
