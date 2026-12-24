package tts

// 在线 TTS 引擎配置、音色目录与各厂商合成实现。统一产出一个音频文件
// （WAV 或 MP3）交给原生 MediaPlayer 播放，语速在播放端统一调节。

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// 支持的在线 TTS 引擎标识。
const (
	ProviderAda      = "ada"      // A哒聚合服务（中继内置 TTS）：客户端只需服务地址 + 令牌
	ProviderEdge     = "edge"     // Edge TTS（微软大声朗读）：免费免 Key
	ProviderDeepSeek = "deepseek" // DeepSeek 官方 TTS
	ProviderStepFun  = "stepfun"  // 阶跃星辰 stepaudio-3-tts 等
	ProviderTencent  = "tencent"  // 腾讯云精品音色 TextToVoice
	ProviderOpenAI   = "openai"   // OpenAI 兼容 /v1/audio/speech（硅基流动等）
)

// DefaultTTSProvider 默认引擎：免费免配置，装上即可直接朗读。
const DefaultTTSProvider = ProviderEdge

// Config 是在线朗读配置（持久化在 mobile.json，按引擎保存各自的键值由调用方管理或在表单切换时保留）。
type Config struct {
	Provider  string `json:"provider,omitempty"`
	APIKey    string `json:"apiKey,omitempty"`    // DeepSeek / StepFun / OpenAI 兼容 Key
	BaseURL   string `json:"baseUrl,omitempty"`   // 可选接口地址覆盖（OpenAI 兼容默认硅基流动）
	Voice     string `json:"voice,omitempty"`     // 音色标识（腾讯为 VoiceType 数字字符串）
	Model     string `json:"model,omitempty"`     // StepFun / OpenAI 兼容模型名
	SecretID  string `json:"secretId,omitempty"`  // 腾讯云 SecretId
	SecretKey string `json:"secretKey,omitempty"` // 腾讯云 SecretKey
	Region    string `json:"region,omitempty"`    // 腾讯云地域，默认 ap-guangzhou
}

// VoiceOption 是引擎的一个推荐音色选项。
type VoiceOption struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// ProviderInfo 描述一个朗读引擎在设置页/引导条里的展示信息。
type ProviderInfo struct {
	ID          string
	Name        string
	ShortName   string // 引擎选择器短名
	Hint        string // 费用/联网说明
	DefaultURL  string // Base URL 占位说明（可编辑时展示）
	NeedsKey    bool
	NeedsSecret bool // 腾讯云双密钥
	CanEditURL  bool
	CanEditMdl  bool
	CanEditVox  bool // 可手输自定义音色（Edge 自定义 ID）
	DefaultMdl  string
	Voices      []VoiceOption
}

// Providers 返回全部可选引擎及音色目录（顺序即设置页展示顺序）。
func Providers() []ProviderInfo {
	return []ProviderInfo{
		{
			ID: ProviderAda, Name: "A哒聚合服务（中继 TTS）", ShortName: "A哒服务",
			Hint:       "由 A哒中继服务统一合成并托管各引擎密钥；手机端无需填写厂商 Key，填服务地址和中继令牌即可。",
			NeedsKey: true, CanEditURL: true, CanEditVox: true, CanEditMdl: true,
			DefaultURL: "http://43.142.64.87:36100",
			DefaultMdl: "edge",
			Voices: []VoiceOption{
				{Label: "使用服务端默认音色", Value: ""},
				{Label: "晓晓 · 女声温暖", Value: "zh-CN-XiaoxiaoNeural"},
				{Label: "云希 · 男声清亮", Value: "zh-CN-YunxiNeural"},
				{Label: "晓伊 · 女声活泼", Value: "zh-CN-XiaoyiNeural"},
			},
		},
		{
			ID: ProviderEdge, Name: "Edge TTS（免费在线）", ShortName: "Edge 免费",
			Hint:       "微软在线神经音色，免费无需 Key、需联网；晓晓/云希适合日常朗读。",
			CanEditVox: true,
			Voices: []VoiceOption{
				{Label: "晓晓 · 女声温暖", Value: "zh-CN-XiaoxiaoNeural"},
				{Label: "晓伊 · 女声活泼", Value: "zh-CN-XiaoyiNeural"},
				{Label: "云希 · 男声清亮", Value: "zh-CN-YunxiNeural"},
				{Label: "云扬 · 男声新闻", Value: "zh-CN-YunyangNeural"},
				{Label: "云健 · 男声沉稳", Value: "zh-CN-YunjianNeural"},
				{Label: "晓涵 · 女声知性", Value: "zh-CN-XiaohanNeural"},
			},
		},
		{
			ID: ProviderDeepSeek, Name: "DeepSeek TTS", ShortName: "DeepSeek",
			Hint:     "官方接口，国内直连稳定，自动剥离 Markdown；限时约 1.5 元/万字符（汉字按 2 计）。到 platform.deepseek.com 获取 API Key。",
			NeedsKey: true,
			Voices: []VoiceOption{
				{Label: "stella · 女声（默认）", Value: "stella"},
				{Label: "tide · 男声", Value: "tide"},
			},
		},
		{
			ID: ProviderStepFun, Name: "阶跃星辰 StepAudio", ShortName: "阶跃",
			Hint:     "stepaudio-3-tts 口语表现细腻（支持暖心栗子等新音色）；也可把模型改为 step-tts-mini 降低单价。到 platform.stepfun.com 获取 Key。",
			NeedsKey: true, CanEditMdl: true,
			DefaultMdl: "stepaudio-3-tts",
			Voices: []VoiceOption{
				{Label: "暖心栗子", Value: "nuanxinlizi"},
				{Label: "轻熟女声", Value: "qingshunvsheng"},
				{Label: "甜润女声", Value: "tianrunnvsheng"},
				{Label: "开朗青年", Value: "kailangqingnian"},
				{Label: "邻家哥哥", Value: "linjiagege"},
				{Label: "经典女声", Value: "jingdiannvsheng"},
				{Label: "磁性男声", Value: "cixingnansheng"},
				{Label: "气质温婉", Value: "elegantgentle-female"},
			},
		},
		{
			ID: ProviderTencent, Name: "腾讯云精品音色", ShortName: "腾讯云",
			Hint:     "腾讯云基础语音合成（精品音色），稳定便宜、支持粤语等；需开通腾讯云语音合成并填 SecretId / SecretKey。",
			NeedsKey: true, NeedsSecret: true,
			Voices: []VoiceOption{
				{Label: "101001 智瑜 · 情感女声", Value: "101001"},
				{Label: "101027 智梅 · 通用女声", Value: "101027"},
				{Label: "101011 智燕 · 新闻女声", Value: "101011"},
				{Label: "101021 智瑞 · 新闻男声", Value: "101021"},
				{Label: "101013 智辉 · 新闻男声", Value: "101013"},
				{Label: "101030 智柯 · 通用男声", Value: "101030"},
				{Label: "101019 智彤 · 粤语女声", Value: "101019"},
			},
		},
		{
			ID: ProviderOpenAI, Name: "OpenAI 兼容接口（硅基流动等）", ShortName: "兼容接口",
			Hint:     "兼容 OpenAI /v1/audio/speech 协议，默认硅基流动（填硅基流动 Key 即可用 CosyVoice2），也可改 Base URL 接其它兼容服务。",
			NeedsKey: true, CanEditURL: true, CanEditMdl: true, CanEditVox: true,
			DefaultURL: "https://api.siliconflow.cn/v1",
			DefaultMdl: "FunAudioLLM/CosyVoice2-0.5B",
			Voices: []VoiceOption{
				{Label: "anna · 女声（硅基）", Value: "FunAudioLLM/CosyVoice2-0.5B:anna"},
				{Label: "alex · 男声（硅基）", Value: "FunAudioLLM/CosyVoice2-0.5B:alex"},
				{Label: "bella · 女声（硅基）", Value: "FunAudioLLM/CosyVoice2-0.5B:bella"},
			},
		},
	}
}

// ProviderByID 查找引擎展示信息；未知引擎回 nil。
func ProviderByID(id string) *ProviderInfo {
	for _, p := range Providers() {
		if p.ID == id {
			cp := p
			return &cp
		}
	}
	return nil
}

// NormalizeConfig 补齐默认引擎、默认音色、默认模型与默认 BaseURL（不改写空字符串以外的用户输入）。
func NormalizeConfig(c Config) Config {
	if ProviderByID(c.Provider) == nil {
		c.Provider = DefaultTTSProvider
	}
	p := ProviderByID(c.Provider)
	c.APIKey = strings.TrimSpace(c.APIKey)
	c.SecretID = strings.TrimSpace(c.SecretID)
	c.Region = strings.TrimSpace(c.Region)
	if c.Region == "" {
		c.Region = "ap-guangzhou"
	}
	c.Voice = strings.TrimSpace(c.Voice)
	if c.Voice == "" && len(p.Voices) > 0 {
		c.Voice = p.Voices[0].Value
	}
	c.Model = strings.TrimSpace(c.Model)
	if c.Model == "" && p.DefaultMdl != "" {
		c.Model = p.DefaultMdl
	}
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if c.BaseURL == "" && p.DefaultURL != "" {
		c.BaseURL = strings.TrimRight(p.DefaultURL, "/")
	}
	return c
}

// ValidateConfig 校验当前引擎所需的凭据/参数；返回用户可读的中文提示（nil 表示可直接朗读）。
func ValidateConfig(c Config) error {
	c = NormalizeConfig(c)
	p := ProviderByID(c.Provider)
	if p == nil {
		return &Error{Code: CodeConfigMissing, Message: "未知的朗读引擎"}
	}
	switch c.Provider {
	case ProviderAda:
		if c.APIKey == "" {
			return &Error{Code: CodeConfigMissing, Message: "A哒聚合服务需要填写中继访问令牌（与中继连接使用同一令牌）"}
		}
		if c.BaseURL == "" {
			return &Error{Code: CodeConfigMissing, Message: "请填写 A哒聚合服务的 HTTP 地址"}
		}
	case ProviderEdge:
		if c.Voice == "" {
			return &Error{Code: CodeConfigMissing, Message: "请选择 Edge 朗读音色"}
		}
	case ProviderDeepSeek:
		if c.APIKey == "" {
			return &Error{Code: CodeConfigMissing, Message: "DeepSeek TTS 需要先填写 DeepSeek API Key（也可切到免费的 Edge TTS）"}
		}
	case ProviderStepFun:
		if c.APIKey == "" {
			return &Error{Code: CodeConfigMissing, Message: "阶跃 TTS 需要先填写 StepFun API Key（也可切到免费的 Edge TTS）"}
		}
	case ProviderTencent:
		if c.SecretID == "" || c.SecretKey == "" {
			return &Error{Code: CodeConfigMissing, Message: "腾讯云精品音色需要填写 SecretId 与 SecretKey（也可切到免费的 Edge TTS）"}
		}
	case ProviderOpenAI:
		if c.APIKey == "" {
			return &Error{Code: CodeConfigMissing, Message: "OpenAI 兼容接口需要填写 API Key（也可切到免费的 Edge TTS）"}
		}
		if c.BaseURL == "" {
			return &Error{Code: CodeConfigMissing, Message: "请填写接口 Base URL"}
		}
	}
	return nil
}

func endpointURL(base, def, suffix string) string {
	b := strings.TrimRight(strings.TrimSpace(base), "/")
	if b == "" {
		b = strings.TrimRight(def, "/")
	}
	if strings.HasSuffix(b, suffix) {
		return b
	}
	if strings.HasSuffix(b, "/v1") {
		return b + strings.TrimPrefix(suffix, "/v1")
	}
	return b + suffix
}

var ttsHTTPClient = &http.Client{
	Timeout: 90 * time.Second,
	Transport: &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConns:        16,
		IdleConnTimeout:     60 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	},
}

// Synthesize 调用所选在线引擎合成文本并写入 outDir 下一个临时音频文件，返回文件路径。
// 调用方负责在播完后删除该文件。
func Synthesize(ctx context.Context, cfg Config, text string, outDir string) (string, error) {
	cfg = NormalizeConfig(cfg)
	text = cleanInlineMarkdown(text)
	if text == "" {
		return "", &Error{Code: CodeSpeakFailed, Message: "这段报告没有可朗读的文字内容"}
	}
	if err := ValidateConfig(cfg); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	switch cfg.Provider {
	case ProviderAda:
		path, err := synthesizeAda(ctx, cfg, text, outDir)
		if err != nil {
			return "", asError(err)
		}
		return path, nil
	case ProviderEdge:
		// 每次生成独立文件名，避免相邻两段覆盖正在播放的文件。
		out := uniqueAudioPath(outDir, "edge", ".mp3")
		if err := synthesizeEdgeMP3(ctx, cfg.Voice, text, out); err != nil {
			return "", asError(err)
		}
		return out, nil
	case ProviderDeepSeek:
		out := uniqueAudioPath(outDir, "deepseek", ".wav")
		if err := synthesizeDeepSeek(ctx, cfg, text, out); err != nil {
			return "", asError(err)
		}
		return out, nil
	case ProviderStepFun:
		out := uniqueAudioPath(outDir, "stepfun", ".wav")
		if err := synthesizeStepFun(ctx, cfg, text, out); err != nil {
			return "", asError(err)
		}
		return out, nil
	case ProviderTencent:
		out := uniqueAudioPath(outDir, "tencent", ".wav")
		if err := synthesizeTencent(ctx, cfg, text, out); err != nil {
			return "", asError(err)
		}
		return out, nil
	case ProviderOpenAI:
		out := uniqueAudioPath(outDir, "openai", ".wav")
		if err := synthesizeOpenAICompat(ctx, cfg, text, out); err != nil {
			return "", asError(err)
		}
		return out, nil
	}
	return "", &Error{Code: CodeConfigMissing, Message: "未知的朗读引擎"}
}

var audioFileSeq atomic.Uint64

func uniqueAudioPath(dir, prefix, ext string) string {
	return fmt.Sprintf("%s%c%s-%d-%d%s", strings.TrimRight(dir, `/\`), '/',
		prefix, time.Now().UnixNano(), audioFileSeq.Add(1), ext)
}

// synthesizeAda 调用 A哒中继服务内置的 /v1/audio/speech 接口。服务端托管各厂商
// 密钥与音色，移动端只带令牌与可选引擎/音色，避免手机暴露上游凭据。
func synthesizeAda(ctx context.Context, cfg Config, text, outDir string) (string, error) {
	endpoint := endpointURL(cfg.BaseURL, "", "/v1/audio/speech")
	payload := map[string]any{"input": text}
	if cfg.Model != "" {
		payload["model"] = cfg.Model
	}
	if cfg.Voice != "" {
		payload["voice"] = cfg.Voice
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	data, err := doAudioHTTP(req, 64<<20)
	if err != nil {
		var se *httpStatusError
		if errors.As(err, &se) {
			msg := strings.TrimSpace(se.Body)
			if se.Code == http.StatusUnauthorized || se.Code == http.StatusForbidden {
				return "", &Error{Code: CodeConfigMissing, Message: "A哒聚合服务令牌不正确或缺失"}
			}
			// 聚合服务的 422 专用于上游内容审核拒绝（服务端映射自 CodeContentRejected）。
			if se.Code == http.StatusUnprocessableEntity {
				if msg == "" {
					msg = "该句被聚合服务内容审核拒绝"
				}
				return "", &Error{Code: CodeContentRejected, Message: msg}
			}
			if msg != "" {
				return "", &Error{Code: CodeSpeakFailed, Message: "A哒聚合服务：" + msg}
			}
			return "", &Error{Code: CodeSpeakFailed, Message: fmt.Sprintf("A哒聚合服务请求失败（HTTP %d）", se.Code)}
		}
		return "", wrapHTTPErr("A哒聚合服务", err)
	}
	ext := ".wav"
	if len(data) >= 3 && string(data[:3]) == "ID3" ||
		len(data) >= 2 && data[0] == 0xff && (data[1]&0xe0) == 0xe0 {
		ext = ".mp3"
	}
	out := uniqueAudioPath(outDir, "ada", ext)
	if err := os.WriteFile(out, data, 0o600); err != nil {
		return "", err
	}
	return out, nil
}

func synthesizeDeepSeek(ctx context.Context, cfg Config, text, outPath string) error {
	endpoint := endpointURL(cfg.BaseURL, "https://api.deepseek.com", "/v1/tools/tts")
	chunks := splitRuneChunks(text, 4000)
	var wavs [][]byte
	for _, ch := range chunks {
		data, err := deepSeekTTSOnce(ctx, endpoint, cfg.APIKey, cfg.Voice, ch)
		if err != nil && ctx.Err() == nil {
			var te *Error
			if errors.As(err, &te) && te.Code == CodeContentRejected {
				// 零宽空格、emoji/变体符、方向控制符常误触 DeepSeek Content Exists Risk；
				// 先剥掉这类隐形/符号字符重试一次，不改变可读文字。
				if san := sanitizeTTSReviewText(ch); san != ch && san != "" {
					data, err = deepSeekTTSOnce(ctx, endpoint, cfg.APIKey, cfg.Voice, san)
				}
			} else if isDeepSeekBusyOrTimeout(err) {
				// 官方 503 繁忙 / 504 超时：稍后自动重试一次。
				timer := time.NewTimer(800 * time.Millisecond)
				select {
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				case <-timer.C:
				}
				data, err = deepSeekTTSOnce(ctx, endpoint, cfg.APIKey, cfg.Voice, ch)
			}
		}
		if err != nil {
			return err
		}
		if !isWAVBytes(data) {
			if msg := extractErrorMessage(data); msg != "" {
				return &Error{Code: CodeSpeakFailed, Message: "DeepSeek 返回了非音频内容：" + msg}
			}
			return &Error{Code: CodeSpeakFailed, Message: "DeepSeek 未返回有效的 WAV 音频"}
		}
		wavs = append(wavs, data)
	}
	return writeWavsToFile(wavs, outPath)
}

func deepSeekTTSOnce(ctx context.Context, endpoint, key, voice, text string) ([]byte, error) {
	if voice != "stella" && voice != "tide" {
		voice = "stella" // 官方仅支持这两个 voice_id，避免手输中文名触发 400
	}
	body, _ := json.Marshal(map[string]any{
		"text": text, "voice_id": voice, "format": "wav", "filter_markdown": true,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	data, err := doAudioHTTP(req, 64<<20)
	if err != nil {
		var se *httpStatusError
		if errors.As(err, &se) && se.Code == http.StatusBadRequest {
			if isDeepSeekContentRisk(se.Body) {
				return nil, &Error{Code: CodeContentRejected, Message: "该句触发了 DeepSeek 内容审核（Content Exists Risk）"}
			}
			detail := strings.TrimSpace(se.Body)
			if detail == "" {
				detail = "没有可朗读的文本或请求参数不合法"
			}
			return nil, &Error{Code: CodeSpeakFailed, Message: "DeepSeek 拒绝了本次请求（HTTP 400）：" + detail}
		}
		return nil, wrapHTTPErr("DeepSeek", err)
	}
	return data, nil
}

func isDeepSeekContentRisk(msg string) bool {
	s := strings.ToLower(msg)
	return strings.Contains(s, "content exists risk") || strings.Contains(s, "content_filter") || strings.Contains(s, "内容审核")
}

func isDeepSeekBusyOrTimeout(err error) bool {
	var se *httpStatusError
	return errors.As(err, &se) && (se.Code == http.StatusServiceUnavailable || se.Code == http.StatusGatewayTimeout)
}

// sanitizeTTSReviewText 去掉容易误触服务端审核的 emoji、区域旗帜、零宽字符、
// 变体选择符与不可见格式控制符（保留正常中英文、数字、标点）。
func sanitizeTTSReviewText(s string) string {
	out := strings.Map(func(r rune) rune {
		switch {
		case r >= 0x1F000 && r <= 0x1FAFF, // emoji 与象形符号（含区域旗帜 1F1E6-1F1FF）
			r >= 0x2600 && r <= 0x27BF,   // 杂项符号与 dingbats
			r >= 0xFE00 && r <= 0xFE0F,   // 变体选择符
			r >= 0xE0000 && r <= 0xE007F, // Unicode tag 隐形字符
			r >= 0x200B && r <= 0x200F,   // ZWSP/ZWNJ/ZWJ/LRM/RLM
			r >= 0x202A && r <= 0x202E,   // 方向嵌入控制符
			r >= 0x2060 && r <= 0x206F,   // word joiner 等不可见格式符
			r == 0xFEFF || r == 0x00AD,   // BOM / soft hyphen
			r < 0x20 && r != '\n' && r != '\t':
			return -1
		default:
			return r
		}
	}, s)
	return strings.Join(strings.Fields(out), " ")
}

func synthesizeStepFun(ctx context.Context, cfg Config, text, outPath string) error {
	endpoint := endpointURL(cfg.BaseURL, "https://api.stepfun.com/v1", "/v1/audio/speech")
	chunks := splitRuneChunks(text, 800)
	var wavs [][]byte
	for _, ch := range chunks {
		body, _ := json.Marshal(map[string]any{
			"model": cfg.Model, "input": ch, "voice": cfg.Voice, "response_format": "wav",
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
		data, err := doAudioHTTP(req, 64<<20)
		if err != nil {
			return wrapHTTPErr("阶跃", err)
		}
		wavs = append(wavs, data)
	}
	return writeWavsToFile(wavs, outPath)
}

func synthesizeOpenAICompat(ctx context.Context, cfg Config, text, outPath string) error {
	endpoint := endpointURL(cfg.BaseURL, "https://api.siliconflow.cn/v1", "/v1/audio/speech")
	chunks := splitRuneChunks(text, 2000)
	var pieces [][]byte
	for _, ch := range chunks {
		body, _ := json.Marshal(map[string]any{
			"model": cfg.Model, "input": ch, "voice": cfg.Voice, "response_format": "wav",
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
		data, err := doAudioHTTP(req, 64<<20)
		if err != nil {
			return wrapHTTPErr("在线接口", err)
		}
		pieces = append(pieces, data)
	}
	return writeAudioPiecesToFile(pieces, outPath)
}

func synthesizeTencent(ctx context.Context, cfg Config, text, outPath string) error {
	voiceType, err := strconv.Atoi(strings.TrimSpace(cfg.Voice))
	if err != nil || voiceType <= 0 {
		voiceType = 101001
	}
	endpoint := strings.TrimSpace(cfg.BaseURL)
	if endpoint == "" {
		endpoint = "https://tts.tencentcloudapi.com"
	}
	// 精品音色单次限制约 150 汉字（全角标点算一个汉字），按 120 rune 保守切分。
	chunks := splitRuneChunks(text, 120)
	var pcmAll []byte
	for _, ch := range chunks {
		payload, _ := json.Marshal(map[string]any{
			"Text": ch, "SessionId": edgeConnectID(), "VoiceType": voiceType,
			"PrimaryLanguage": 1, "SampleRate": 16000, "Codec": "pcm", "ModelType": 1, "ProjectId": 0,
		})
		headers, err := tencentSignHeaders(cfg.SecretID, cfg.SecretKey, cfg.Region, payload, time.Now())
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := ttsHTTPClient.Do(req)
		if err != nil {
			return &Error{Code: CodeSpeakFailed, Message: "连接腾讯云失败：" + err.Error()}
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if readErr != nil {
			return readErr
		}
		var decoded struct {
			Response struct {
				Audio string `json:"Audio"`
				Error *struct {
					Code    string `json:"Code"`
					Message string `json:"Message"`
				} `json:"Error"`
			} `json:"Response"`
		}
		if json.Unmarshal(raw, &decoded) != nil {
			return &Error{Code: CodeSpeakFailed, Message: fmt.Sprintf("腾讯云返回无法解析（HTTP %d）", resp.StatusCode)}
		}
		if resp.StatusCode != http.StatusOK || decoded.Response.Error != nil {
			code, msg := "", ""
			if decoded.Response.Error != nil {
				code, msg = decoded.Response.Error.Code, decoded.Response.Error.Message
			}
			return &Error{Code: CodeSpeakFailed, Message: tencentFriendlyError(code, msg)}
		}
		pcm, err := base64.StdEncoding.DecodeString(decoded.Response.Audio)
		if err != nil || len(pcm) == 0 {
			return &Error{Code: CodeSpeakFailed, Message: "腾讯云返回了空音频"}
		}
		pcmAll = append(pcmAll, pcm...)
	}
	return os.WriteFile(outPath, encodePCMToWAV(pcmAll, 16000, 1, 16), 0o600)
}

func tencentFriendlyError(code, msg string) string {
	switch {
	case strings.HasPrefix(code, "AuthFailure"), code == "InvalidParameterValue.SecretIdNotFound":
		return "腾讯云密钥无效或签名鉴权失败，请核对 SecretId/SecretKey"
	case code == "UnsupportedOperation.ServerNotOpen":
		return "腾讯云尚未开通「语音合成」服务，请到控制台开通后再试"
	case code == "UnsupportedOperation.NoFreeAccount" || code == "UnsupportedOperation.AccountArrears":
		return "腾讯云免费资源包已用尽或账户欠费，请到控制台充值/开通后付费"
	case code == "InvalidParameterValue.VoiceType":
		return "腾讯云音色 ID 不支持或无效（请选用精品音色 101xxx）"
	case code != "":
		return fmt.Sprintf("腾讯云合成失败（%s）：%s", code, msg)
	}
	return "腾讯云语音合成请求失败"
}

// ---- 腾讯云 TC3-HMAC-SHA256 签名 ----

func tencentSignHeaders(secretID, secretKey, region string, payload []byte, now time.Time) (map[string]string, error) {
	if secretID == "" || secretKey == "" {
		return nil, &Error{Code: CodeConfigMissing, Message: "缺少腾讯云 SecretId 或 SecretKey"}
	}
	if region == "" {
		region = "ap-guangzhou"
	}
	host := "tts.tencentcloudapi.com"
	const (
		algorithm = "TC3-HMAC-SHA256"
		service   = "tts"
		action    = "TextToVoice"
		version   = "2019-08-23"
	)
	timestamp := strconv.FormatInt(now.Unix(), 10)
	date := now.UTC().Format("2006-01-02")
	contentType := "application/json; charset=utf-8"

	hashedPayload := sha256Hex(payload)
	canonicalHeaders := "content-type:" + contentType + "\n" +
		"host:" + host + "\n" +
		"x-tc-action:" + strings.ToLower(action) + "\n"
	signedHeaders := "content-type;host;x-tc-action"
	canonicalRequest := "POST\n/\n\n" + canonicalHeaders + "\n" + signedHeaders + "\n" + hashedPayload

	credentialScope := date + "/" + service + "/tc3_request"
	stringToSign := algorithm + "\n" + timestamp + "\n" + credentialScope + "\n" + sha256Hex([]byte(canonicalRequest))

	secretDate := hmacSHA256([]byte("TC3"+secretKey), []byte(date))
	secretService := hmacSHA256(secretDate, []byte(service))
	secretSigning := hmacSHA256(secretService, []byte("tc3_request"))
	signature := hex.EncodeToString(hmacSHA256(secretSigning, []byte(stringToSign)))
	auth := algorithm + " Credential=" + secretID + "/" + credentialScope +
		", SignedHeaders=" + signedHeaders + ", Signature=" + signature

	return map[string]string{
		"Authorization":  auth,
		"Content-Type":   contentType,
		"Host":           host,
		"X-TC-Action":    action,
		"X-TC-Version":   version,
		"X-TC-Region":    region,
		"X-TC-Timestamp": timestamp,
	}, nil
}

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func hmacSHA256(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(data)
	return h.Sum(nil)
}

// ---- 通用 HTTP 与音频文件写入 ----

type httpStatusError struct {
	Code int
	Body string
}

func (e *httpStatusError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.Code, e.Body) }

func doAudioHTTP(req *http.Request, maxBytes int64) ([]byte, error) {
	resp, err := ttsHTTPClient.Do(req)
	if err != nil {
		return nil, &Error{Code: CodeSpeakFailed, Message: "连接语音服务失败：" + err.Error()}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return nil, &Error{Code: CodeSpeakFailed, Message: "读取音频流中断：" + err.Error()}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &httpStatusError{Code: resp.StatusCode, Body: extractErrorMessage(data)}
	}
	return data, nil
}

func wrapHTTPErr(vendor string, err error) error {
	var se *httpStatusError
	if errors.As(err, &se) {
		msg := strings.TrimSpace(se.Body)
		switch se.Code {
		case 400:
			if msg == "" {
				msg = "文本内容不合法或未通过审核（服务端未返回具体原因）"
			}
		case 401, 403:
			msg = "API Key 无效或无权限，请检查朗读服务密钥"
		case 402:
			msg = "账户余额不足，请先到平台充值"
		case 429:
			msg = "请求过于频繁，请稍等几秒再试"
		case 503, 504:
			msg = "语音服务繁忙或超时，请稍后重试"
		}
		if msg != "" {
			return &Error{Code: CodeSpeakFailed, Message: vendor + "：" + msg}
		}
		return &Error{Code: CodeSpeakFailed, Message: fmt.Sprintf("%s：请求失败（HTTP %d）", vendor, se.Code)}
	}
	var te *Error
	if errors.As(err, &te) {
		return te
	}
	return &Error{Code: CodeSpeakFailed, Message: vendor + "：" + err.Error()}
}

func extractErrorMessage(raw []byte) string {
	var v struct {
		Error *struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
		Message string `json:"message"`
		Detail  string `json:"detail"`
	}
	if json.Unmarshal(raw, &v) == nil {
		if v.Error != nil && v.Error.Message != "" {
			return clipRunes(v.Error.Message, 120)
		}
		if v.Message != "" {
			return clipRunes(v.Message, 120)
		}
		if v.Detail != "" {
			return clipRunes(v.Detail, 120)
		}
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 0 && !bytes.HasPrefix(raw, []byte("RIFF")) && !bytes.HasPrefix(raw, []byte{0xff, 0xfb}) {
		return clipRunes(s, 120)
	}
	return ""
}

func clipRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max]) + "…"
}

func isWAVBytes(b []byte) bool {
	return len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE"
}

// extractWAVPCM 解析 WAV 的 fmt 参数和 data 负载。对流式 WAV 头中占位的超大
// data 长度做了容错（取到文件尾为止）。
func extractWAVPCM(raw []byte) (pcm []byte, sampleRate uint32, err error) {
	if !isWAVBytes(raw) {
		return nil, 0, errors.New("不是 WAV 数据")
	}
	sampleRate = 24000
	for off := 12; off+8 <= len(raw); {
		id := string(raw[off : off+4])
		sz := int(binary.LittleEndian.Uint32(raw[off+4 : off+8]))
		start := off + 8
		if sz < 0 || start > len(raw) {
			break
		}
		switch id {
		case "fmt ":
			if sz >= 16 && start+16 <= len(raw) {
				sr := binary.LittleEndian.Uint32(raw[start+4 : start+8])
				if sr > 0 {
					sampleRate = sr
				}
			}
		case "data":
			end := len(raw)
			if sz <= end-start {
				end = start + sz
			}
			return raw[start:end], sampleRate, nil
		}
		if sz > len(raw)-start {
			break
		}
		off = start + sz + (sz & 1)
	}
	return nil, 0, errors.New("WAV 中找不到 data 数据块")
}

func encodePCMToWAV(pcm []byte, sampleRate, channels, bits uint32) []byte {
	byteRate := sampleRate * channels * (bits / 8)
	blockAlign := uint16(channels * (bits / 8))
	out := make([]byte, 44, 44+len(pcm))
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], uint32(36+len(pcm)))
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16)
	binary.LittleEndian.PutUint16(out[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(out[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(out[24:28], sampleRate)
	binary.LittleEndian.PutUint32(out[28:32], byteRate)
	binary.LittleEndian.PutUint16(out[32:34], blockAlign)
	binary.LittleEndian.PutUint16(out[34:36], uint16(bits))
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], uint32(len(pcm)))
	out = append(out, pcm...)
	return out
}

func writeWavsToFile(wavs [][]byte, outPath string) error {
	return writeAudioPiecesToFile(wavs, outPath)
}

func writeAudioPiecesToFile(pieces [][]byte, outPath string) error {
	if len(pieces) == 0 {
		return &Error{Code: CodeSpeakFailed, Message: "未收到音频数据"}
	}
	if !isWAVBytes(pieces[0]) {
		// 非 WAV（例如个别兼容接口回 MP3）：直接拼接原始音频字节落盘，MediaPlayer 可解。
		var all []byte
		for _, p := range pieces {
			all = append(all, p...)
		}
		if len(all) == 0 {
			return &Error{Code: CodeSpeakFailed, Message: "语音服务返回了空音频"}
		}
		return os.WriteFile(outPath, all, 0o600)
	}
	var pcmAll []byte
	sampleRate := uint32(24000)
	for i, p := range pieces {
		pcm, sr, err := extractWAVPCM(p)
		if err != nil {
			return &Error{Code: CodeSpeakFailed, Message: "音频数据格式异常：" + err.Error()}
		}
		if i == 0 && sr > 0 {
			sampleRate = sr
		}
		pcmAll = append(pcmAll, pcm...)
	}
	if len(pcmAll) == 0 {
		return &Error{Code: CodeSpeakFailed, Message: "语音服务返回了空音频"}
	}
	return os.WriteFile(outPath, encodePCMToWAV(pcmAll, sampleRate, 1, 16), 0o600)
}

func splitRuneChunks(text string, maxRunes int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	r := []rune(text)
	if len(r) <= maxRunes {
		return []string{text}
	}
	var out []string
	for len(r) > maxRunes {
		cut := maxRunes
		for i := maxRunes; i > maxRunes*3/5; i-- {
			if strings.ContainsRune("。！？；，、.!? \n", r[i]) {
				cut = i + 1
				break
			}
		}
		chunk := strings.TrimSpace(string(r[:cut]))
		if chunk != "" {
			out = append(out, chunk)
		}
		r = []rune(strings.TrimSpace(string(r[cut:])))
	}
	if len(r) > 0 {
		out = append(out, string(r))
	}
	return out
}

var (
	reMdLink  = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
	reURL     = regexp.MustCompile(`https?://[^\s，。；）)】\]]+`)
	reMdChars = regexp.MustCompile("[`*_~#]+")
	reSpaces  = regexp.MustCompile(`[ \t]{2,}`)
)

// cleanInlineMarkdown 去掉会影响朗读听感的行内 Markdown 符号与裸链接。
func cleanInlineMarkdown(s string) string {
	s = reMdLink.ReplaceAllString(s, "$1")
	s = reURL.ReplaceAllString(s, "")
	s = reMdChars.ReplaceAllString(s, "")
	s = reSpaces.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}
