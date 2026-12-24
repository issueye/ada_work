// Command ada-relay 是独立部署的 TCP 中继服务：按房间配对电脑端与移动端并逐行透传 RPC。
//
// 它复用 platform/host/relay 的握手与转发实现，与桌面端「RPC 连接」和 ada_mobile 兼容；
// 独立进程只依赖标准库与中继包，可放在有公网入口的小主机上运行。
package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	hostrelay "github.com/issueye/ada_go_v2/platform/host/relay"
	"github.com/issueye/ada_go_v2/platform/tts"
	"github.com/issueye/ada_go_v2/platform/version"
)

const defaultMaxRooms = 256

type config struct {
	Listen       string        `json:"listen"`
	Token        string        `json:"token,omitempty"`
	MaxRooms     int           `json:"maxRooms,omitempty"`
	TLSCert      string        `json:"tlsCert,omitempty"`
	TLSKey       string        `json:"tlsKey,omitempty"`
	HealthListen string        `json:"healthListen,omitempty"`
	TTSListen    string        `json:"ttsListen,omitempty"`
	TTS          tts.APIConfig `json:"tts,omitempty"`
	configPath   string        // 内部记录配置文件路径，供 TTS 管理接口持久化改动
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

// run 把参数解析和运行期失败分开：用法/配置错误返回 2，监听或运行失败返回 1。
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if wantsVersion(args) {
		fmt.Fprintf(stdout, "%s %s\n", "ada-relay", version.String())
		return 0
	}
	cfg, err := parseOptions(args)
	if errors.Is(err, flag.ErrHelp) {
		printUsage(stderr)
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "ada-relay: %v\n\n", err)
		printUsage(stderr)
		return 2
	}
	return serve(ctx, cfg, stdout, stderr)
}

// wantsVersion 在读取配置前识别版本查询，避免 -version 被缺失或不存在的配置文件挡住。
func wantsVersion(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "-version" || a == "--version" || a == "-version=true" || a == "--version=true" {
			return true
		}
	}
	return false
}

func parseOptions(args []string) (config, error) {
	configPath, err := scanConfigPath(args)
	if err != nil {
		return config{}, err
	}
	cfg := config{MaxRooms: defaultMaxRooms}
	if configPath != "" {
		loaded, loadErr := readConfigFile(configPath)
		if loadErr != nil {
			return config{}, loadErr
		}
		cfg = loaded
		if cfg.MaxRooms == 0 {
			cfg.MaxRooms = defaultMaxRooms
		}
	}
	if err := applyEnvironment(&cfg); err != nil {
		return config{}, err
	}

	fs := flag.NewFlagSet("ada-relay", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	listen := fs.String("listen", cfg.Listen, "监听地址，例如 0.0.0.0:17900")
	token := fs.String("token", cfg.Token, "访问令牌；非回环监听必须设置（建议用环境变量传入）")
	maxRooms := fs.Int("max-rooms", cfg.MaxRooms, "同时保留的房间数上限")
	tlsCert := fs.String("tls-cert", cfg.TLSCert, "TLS 证书文件（PEM）；与 -tls-key 同时提供")
	tlsKey := fs.String("tls-key", cfg.TLSKey, "TLS 私钥文件（PEM）；与 -tls-cert 同时提供")
	healthListen := fs.String("health-listen", cfg.HealthListen, "可选的本机健康检查 HTTP 监听地址")
	ttsListen := fs.String("tts-listen", cfg.TTSListen, "可选的对外 HTTP 监听地址，提供 TTS 合成接口 /v1/audio/speech")
	_ = fs.String("config", configPath, "JSON 配置文件路径")
	_ = fs.Bool("version", false, "打印版本后退出")
	if err := fs.Parse(args); err != nil {
		return config{}, err
	}
	if fs.NArg() > 0 {
		return config{}, fmt.Errorf("多余的参数 %q", fs.Arg(0))
	}
	cfg.Listen = strings.TrimSpace(*listen)
	cfg.Token = *token
	cfg.MaxRooms = *maxRooms
	cfg.TLSCert = strings.TrimSpace(*tlsCert)
	cfg.TLSKey = strings.TrimSpace(*tlsKey)
	cfg.HealthListen = strings.TrimSpace(*healthListen)
	cfg.TTSListen = strings.TrimSpace(*ttsListen)
	cfg.configPath = configPath
	return cfg, nil
}

// scanConfigPath 先找出配置文件，再把配置值作为命令行参数的默认值，实现“参数 > 环境 > 配置 > 默认”。
func scanConfigPath(args []string) (string, error) {
	path := strings.TrimSpace(os.Getenv("ADA_RELAY_CONFIG"))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		switch {
		case a == "-config" || a == "--config":
			if i+1 >= len(args) {
				return "", errors.New("参数 -config 缺少文件路径")
			}
			path = strings.TrimSpace(args[i+1])
			i++
		case strings.HasPrefix(a, "-config="):
			path = strings.TrimSpace(strings.TrimPrefix(a, "-config="))
		case strings.HasPrefix(a, "--config="):
			path = strings.TrimSpace(strings.TrimPrefix(a, "--config="))
		}
	}
	return path, nil
}

func readConfigFile(path string) (config, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return config{}, fmt.Errorf("解析配置文件路径失败: %w", err)
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return config{}, fmt.Errorf("读取配置文件失败: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var cfg config
	if err := dec.Decode(&cfg); err != nil {
		return config{}, fmt.Errorf("解析配置文件 %s 失败: %w", path, err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return config{}, fmt.Errorf("配置文件 %s 只能包含一个 JSON 对象", path)
	}
	cfg.Listen = strings.TrimSpace(cfg.Listen)
	cfg.TLSCert = strings.TrimSpace(cfg.TLSCert)
	cfg.TLSKey = strings.TrimSpace(cfg.TLSKey)
	cfg.HealthListen = strings.TrimSpace(cfg.HealthListen)
	cfg.TTSListen = strings.TrimSpace(cfg.TTSListen)
	// 配置里的相对证书路径按配置文件所在目录解析，避免启动目录不同导致找不到证书。
	base := filepath.Dir(abs)
	if cfg.TLSCert != "" && !filepath.IsAbs(cfg.TLSCert) {
		cfg.TLSCert = filepath.Join(base, cfg.TLSCert)
	}
	if cfg.TLSKey != "" && !filepath.IsAbs(cfg.TLSKey) {
		cfg.TLSKey = filepath.Join(base, cfg.TLSKey)
	}
	return cfg, nil
}

func applyEnvironment(cfg *config) error {
	set := func(key string, dst *string) {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			*dst = v
		}
	}
	set("ADA_RELAY_LISTEN", &cfg.Listen)
	if v := os.Getenv("ADA_RELAY_TOKEN"); v != "" {
		cfg.Token = v
	}
	set("ADA_RELAY_TLS_CERT", &cfg.TLSCert)
	set("ADA_RELAY_TLS_KEY", &cfg.TLSKey)
	set("ADA_RELAY_HEALTH_LISTEN", &cfg.HealthListen)
	set("ADA_RELAY_TTS_LISTEN", &cfg.TTSListen)
	if v := strings.TrimSpace(os.Getenv("ADA_RELAY_MAX_ROOMS")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return fmt.Errorf("环境变量 ADA_RELAY_MAX_ROOMS 应为正整数（收到 %q）", v)
		}
		cfg.MaxRooms = n
	}
	return nil
}

func serve(ctx context.Context, cfg config, stdout, stderr io.Writer) int {
	cfg, err := validateConfig(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "ada-relay: 配置错误: %v\n", err)
		return 2
	}
	var tlsConfig *tls.Config
	if cfg.TLSCert != "" {
		cert, loadErr := tls.LoadX509KeyPair(cfg.TLSCert, cfg.TLSKey)
		if loadErr != nil {
			fmt.Fprintf(stderr, "ada-relay: 加载 TLS 证书或私钥失败: %v\n", loadErr)
			return 1
		}
		tlsConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		fmt.Fprintf(stderr, "ada-relay: 监听 %s 失败: %v\n", cfg.Listen, err)
		return 1
	}
	bound := ln.Addr().String()
	scheme := "tcp"
	if tlsConfig != nil {
		ln = tls.NewListener(ln, tlsConfig)
		scheme = "tls"
	}
	fmt.Fprintf(stdout, "中继服务: %s://%s\n", scheme, bound)
	if tlsConfig == nil {
		fmt.Fprintln(stderr, "提示: 当前为明文 TCP；公网部署建议配置 TLS，并让客户端使用 tls:// 中继地址。")
	}

	var relaySrv atomic.Pointer[hostrelay.Server]
	var ttsAPI *tts.APIServer
	if cfg.TTSListen != "" {
		api, apiErr := tts.NewAPIServer(cfg.TTS, log.New(stderr, "TTS: ", log.LstdFlags).Printf, cfg.configPath)
		if apiErr != nil {
			_ = ln.Close()
			fmt.Fprintf(stderr, "ada-relay: %v\n", apiErr)
			return 2
		}
		ttsAPI = api
	}

	handler := buildHTTPHandler(cfg, &relaySrv, ttsAPI)
	type httpListener struct {
		name string
		srv  *http.Server
		done chan error
	}
	var httpListeners []httpListener
	seenAddr := map[string]bool{}
	addHTTP := func(name, addr string, writeTimeout time.Duration) bool {
		if addr == "" || seenAddr[addr] {
			return true
		}
		httpLn, listenErr := net.Listen("tcp", addr)
		if listenErr != nil {
			_ = ln.Close()
			fmt.Fprintf(stderr, "ada-relay: %s监听 %s 失败: %v\n", name, addr, listenErr)
			return false
		}
		seenAddr[addr] = true
		srv := &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
			WriteTimeout:      writeTimeout,
			IdleTimeout:       60 * time.Second,
		}
		done := make(chan error, 1)
		go func() { done <- srv.Serve(httpLn) }()
		httpListeners = append(httpListeners, httpListener{name: name, srv: srv, done: done})
		fmt.Fprintf(stderr, "%s: http://%s/healthz\n", name, httpLn.Addr().String())
		return true
	}
	if !addHTTP("健康检查", cfg.HealthListen, 10*time.Second) {
		return 1
	}
	if !addHTTP("TTS 服务", cfg.TTSListen, time.Duration(cfg.TTS.RequestTimeout+10)*time.Second) {
		return 1
	}
	if ttsAPI != nil && cfg.TTSListen == "" {
		if !addHTTP("TTS 服务", cfg.HealthListen, time.Duration(cfg.TTS.RequestTimeout+10)*time.Second) {
			return 1
		}
	}
	httpDone := make(chan error, len(httpListeners)+2)
	for _, hl := range httpListeners {
		hl := hl
		go func() {
			err := <-hl.done
			if err == nil {
				err = errors.New("服务意外退出")
			}
			httpDone <- fmt.Errorf("%s失败: %w", hl.name, err)
		}()
	}

	logger := log.New(stderr, "中继: ", log.LstdFlags)
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- hostrelay.ServeTCP(ctx, ln, hostrelay.ServerOptions{
			Token: cfg.Token, MaxRooms: cfg.MaxRooms, Logf: logger.Printf,
			OnServerCreated: func(s *hostrelay.Server) { relaySrv.Store(s) },
		})
	}()

	var runErr error
	select {
	case runErr = <-serveDone:
	case herr := <-httpDone:
		if herr == nil {
			herr = errors.New("服务意外退出")
		}
		runErr = fmt.Errorf("HTTP 服务失败: %w", herr)
		_ = ln.Close()
		<-serveDone
	case <-ctx.Done():
		_ = ln.Close()
		runErr = <-serveDone
	}
	_ = ln.Close()
	for _, hl := range httpListeners {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		herr := hl.srv.Shutdown(shutdownCtx)
		cancel()
		if herr != nil {
			_ = hl.srv.Close()
			if runErr == nil {
				runErr = fmt.Errorf("关闭%s失败: %w", hl.name, herr)
			}
		}
		select {
		case soErr := <-hl.done:
			if soErr != nil && !errors.Is(soErr, http.ErrServerClosed) && runErr == nil {
				runErr = fmt.Errorf("%s失败: %w", hl.name, soErr)
			}
		default:
		}
	}
	if runErr != nil {
		fmt.Fprintf(stderr, "ada-relay: 中继服务失败: %v\n", runErr)
		return 1
	}
	fmt.Fprintln(stdout, "已停止。")
	return 0
}

// buildHTTPHandler 组装中继健康检查、房间快照与 TTS 合成路由；共用同一套令牌鉴权。
func buildHTTPHandler(cfg config, relaySrv *atomic.Pointer[hostrelay.Server], ttsAPI *tts.APIServer) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthHandler)
	mux.HandleFunc("/readyz", healthHandler)
	// /api/rooms 只允许本机回环访问，且需带 Bearer 中继令牌；由本机 Web 控制台后端代理。
	mux.HandleFunc("/api/rooms", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		remoteHost, _, splitErr := net.SplitHostPort(r.RemoteAddr)
		if splitErr != nil || !isLoopbackHost(remoteHost) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"仅允许本机查询"}`))
			return
		}
		if !checkBearer(w, r, cfg.Token) {
			return
		}
		srv := relaySrv.Load()
		if srv == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"中继尚未就绪"}`))
			return
		}
		srv.ServeSnapshotHTTP(w, r)
	})
	if ttsAPI != nil {
		ttsHandler := ttsAPI.Handler()
		withAuth := func(w http.ResponseWriter, r *http.Request) {
			if !checkBearer(w, r, cfg.Token) {
				return
			}
			ttsHandler.ServeHTTP(w, r)
		}
		// 所有 /v1/ 路由统一走令牌鉴权，具体路径由 tts.APIServer.Handler 分派。
		mux.HandleFunc("/v1/", withAuth)
	}
	return mux
}

func checkBearer(w http.ResponseWriter, r *http.Request, token string) bool {
	got := strings.TrimSpace(r.Header.Get("Authorization"))
	if got != "" {
		if strings.HasPrefix(strings.ToLower(got), "bearer ") {
			got = strings.TrimSpace(got[7:])
		} else {
			got = ""
		}
	}
	if got == "" {
		got = strings.TrimSpace(r.Header.Get("X-API-Key"))
	}
	if token == "" || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"令牌不正确或缺失","type":"tts_error"}}`))
		return false
	}
	return true
}

func validateConfig(cfg config) (config, error) {
	cfg.Listen = strings.TrimSpace(cfg.Listen)
	if cfg.Listen == "" {
		return config{}, errors.New("缺少监听地址，请设置 -listen、ADA_RELAY_LISTEN 或配置文件的 listen")
	}
	if strings.TrimSpace(cfg.Token) == "" {
		cfg.Token = ""
	}
	host, _, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return config{}, fmt.Errorf("监听地址应为 host:port（收到 %q）", cfg.Listen)
	}
	if cfg.Token == "" && !isLoopbackHost(host) {
		return config{}, fmt.Errorf("监听 %s 会暴露到网络，必须设置 -token 或 ADA_RELAY_TOKEN", cfg.Listen)
	}
	if cfg.MaxRooms <= 0 {
		return config{}, errors.New("房间数上限 -max-rooms 必须为正整数")
	}
	if (cfg.TLSCert == "") != (cfg.TLSKey == "") {
		return config{}, errors.New("-tls-cert 与 -tls-key 必须同时提供")
	}
	if cfg.HealthListen != "" {
		if _, _, err := net.SplitHostPort(cfg.HealthListen); err != nil {
			return config{}, fmt.Errorf("健康检查地址应为 host:port（收到 %q）", cfg.HealthListen)
		}
	}
	if cfg.TTSListen != "" {
		host, _, err := net.SplitHostPort(cfg.TTSListen)
		if err != nil {
			return config{}, fmt.Errorf("TTS 监听地址应为 host:port（收到 %q）", cfg.TTSListen)
		}
		if cfg.Token == "" && !isLoopbackHost(host) {
			return config{}, fmt.Errorf("TTS 监听 %s 会暴露到网络，必须设置 -token 或 ADA_RELAY_TOKEN", cfg.TTSListen)
		}
	}
	return cfg, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func healthHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = io.WriteString(w, "{\"status\":\"ok\"}\n")
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintf(w, `ada-relay %s — A哒独立中继服务

用法:
  ada-relay -listen 0.0.0.0:17900 -token <令牌>
  ada-relay -config relay.json
  ADA_RELAY_TOKEN=<令牌> ada-relay -listen 0.0.0.0:17900 -tls-cert server.crt -tls-key server.key

参数:
  -listen 地址         监听地址；非回环监听必须设置访问令牌
  -token 令牌          电脑端与手机端共用；建议用 ADA_RELAY_TOKEN 传入，避免出现在进程命令行
  -max-rooms N         同时保留的房间数上限，默认 %d；每个房间一台电脑端 + 一部手机端
  -tls-cert 文件       TLS 证书（PEM），与 -tls-key 同时提供；客户端中继地址写 tls://主机:端口
  -tls-key 文件        TLS 私钥（PEM）；证书须覆盖客户端连接使用的主机名
  -health-listen 地址  可选本机 HTTP 监听：GET /healthz、/readyz（公开），/api/rooms（回环+令牌）
  -tts-listen 地址     可选对外 HTTP 监听，聚合提供 TTS 接口（需令牌）：
                       POST /v1/audio/speech、GET /v1/voices、GET /healthz、
                       GET/POST /v1/tts/config（管理页配置各引擎凭据，改动写回 -config 文件）
  -config 文件         JSON 配置；相对证书路径按配置文件目录解析
  -version             打印版本后退出

环境变量: ADA_RELAY_CONFIG、ADA_RELAY_LISTEN、ADA_RELAY_TOKEN、ADA_RELAY_MAX_ROOMS、
          ADA_RELAY_TLS_CERT、ADA_RELAY_TLS_KEY、ADA_RELAY_HEALTH_LISTEN、ADA_RELAY_TTS_LISTEN。
优先级: 命令行参数 > 环境变量 > 配置文件 > 默认值。

配置文件字段（JSON，未知字段会被拒绝）:
  listen、token、maxRooms、tlsCert、tlsKey、healthListen、ttsListen、tts
  tts 段可托管各引擎凭据，例如：
    "tts": {"defaultProvider": "edge", "providers": {"edge": {"voice": "zh-CN-XiaoxiaoNeural"}}}

电脑端: ada rpc --relay tls://主机:17900 --room 房间 -token 令牌
移动端: 连接模式选中继，中继地址填 tls://主机:17900，房间与令牌保持两端一致；
        朗读引擎选「A哒聚合服务」，服务地址填 http://主机:36100，令牌同上。
中继对 TCP 只做握手鉴权与按行转发，不解析 RPC，也不终止 RPC 自身的令牌校验；
HTTP 侧由同一令牌保护 TTS 合成与房间快照接口。
`, version.String(), defaultMaxRooms)
}
