package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	hostrelay "github.com/issueye/ada_go_v2/platform/host/relay"
	"github.com/issueye/ada_go_v2/platform/version"
)

var relayEnvKeys = []string{
	"ADA_RELAY_CONFIG", "ADA_RELAY_LISTEN", "ADA_RELAY_TOKEN", "ADA_RELAY_MAX_ROOMS",
	"ADA_RELAY_TLS_CERT", "ADA_RELAY_TLS_KEY", "ADA_RELAY_HEALTH_LISTEN", "ADA_RELAY_TTS_LISTEN",
}

func clearRelayEnv(t *testing.T) {
	t.Helper()
	for _, key := range relayEnvKeys {
		t.Setenv(key, "")
	}
}

// lockedBuffer 供 run 的后台 goroutine 写、测试线程轮询读，避免 bytes.Buffer 数据竞争。
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func waitForPattern(t *testing.T, buf *lockedBuffer, pattern string) []string {
	t.Helper()
	re := regexp.MustCompile(pattern)
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if m := re.FindStringSubmatch(buf.String()); len(m) > 0 {
			return m
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等待输出 %q 超时，当前输出: %q", pattern, buf.String())
	return nil
}

func TestVersionHelpAndBadOptions(t *testing.T) {
	clearRelayEnv(t)
	var out, errOut lockedBuffer
	if code := run(context.Background(), []string{"-version"}, &out, &errOut); code != 0 {
		t.Fatalf("-version 应返回 0，实际 %d: %s", code, errOut.String())
	}
	if got, want := out.String(), "ada-relay "+version.String()+"\n"; got != want {
		t.Fatalf("版本输出 = %q，期望 %q", got, want)
	}

	out = lockedBuffer{}
	errOut = lockedBuffer{}
	if code := run(context.Background(), []string{"-h"}, &out, &errOut); code != 0 {
		t.Fatalf("-h 应返回 0，实际 %d", code)
	}
	for _, want := range []string{"ADA_RELAY_TOKEN", "-tls-cert", "-health-listen", "tls://"} {
		if !strings.Contains(errOut.String(), want) {
			t.Fatalf("用法缺少 %q:\n%s", want, errOut.String())
		}
	}

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"缺少监听", nil, "缺少监听地址"},
		{"未知参数", []string{"-bogus"}, "flag provided but not defined"},
		{"多余位置参数", []string{"-listen", "127.0.0.1:0", "extra"}, "多余的参数"},
		{"对外无令牌", []string{"-listen", "0.0.0.0:17900"}, "必须设置"},
		{"非回环IP无令牌", []string{"-listen", "192.0.2.10:17900"}, "必须设置"},
		{"房间上限为零", []string{"-listen", "127.0.0.1:0", "-max-rooms", "0"}, "正整数"},
		{"TLS只给证书", []string{"-listen", "127.0.0.1:0", "-tls-cert", "cert.pem"}, "必须同时提供"},
		{"健康检查地址非法", []string{"-listen", "127.0.0.1:0", "-health-listen", "bad"}, "host:port"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, errOut := &lockedBuffer{}, &lockedBuffer{}
			if code := run(context.Background(), tc.args, out, errOut); code != 2 {
				t.Fatalf("退出码应为 2，实际 %d；out=%s err=%s", code, out.String(), errOut.String())
			}
			if !strings.Contains(errOut.String(), tc.want) {
				t.Fatalf("错误输出应包含 %q，实际 %q", tc.want, errOut.String())
			}
		})
	}

	// 证书文件在监听前加载；坏路径是运行期错误（1），不是用法错误。
	errOut = lockedBuffer{}
	code := run(context.Background(), []string{"-listen", "127.0.0.1:0", "-tls-cert", "missing.crt", "-tls-key", "missing.key"}, &lockedBuffer{}, &errOut)
	if code != 1 || !strings.Contains(errOut.String(), "加载 TLS 证书或私钥失败") {
		t.Fatalf("坏证书应以退出码 1 失败，实际 %d: %s", code, errOut.String())
	}
}

func TestOptionsPrecedenceAndConfigValidation(t *testing.T) {
	clearRelayEnv(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "relay.json")
	raw := `{
		"listen": "0.0.0.0:19000",
		"token": "file-tok",
		"maxRooms": 12,
		"tlsCert": "certs/server.crt",
		"tlsKey": "certs/server.key",
		"healthListen": "127.0.0.1:19001"
	}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := parseOptions([]string{"-config", cfgPath})
	if err != nil {
		t.Fatalf("解析合法配置失败: %v", err)
	}
	if cfg.Listen != "0.0.0.0:19000" || cfg.Token != "file-tok" || cfg.MaxRooms != 12 || cfg.HealthListen != "127.0.0.1:19001" {
		t.Fatalf("配置文件值不符: %+v", cfg)
	}
	if want := filepath.Join(dir, "certs", "server.crt"); cfg.TLSCert != want {
		t.Fatalf("相对证书路径应相对配置目录解析，得到 %q，期望 %q", cfg.TLSCert, want)
	}
	if want := filepath.Join(dir, "certs", "server.key"); cfg.TLSKey != want {
		t.Fatalf("相对私钥路径应相对配置目录解析，得到 %q，期望 %q", cfg.TLSKey, want)
	}

	// 环境变量覆盖配置文件。
	envCert := filepath.Join(dir, "env-server.crt")
	envKey := filepath.Join(dir, "env-server.key")
	t.Setenv("ADA_RELAY_LISTEN", "127.0.0.1:19100")
	t.Setenv("ADA_RELAY_TOKEN", "env-tok")
	t.Setenv("ADA_RELAY_MAX_ROOMS", "34")
	t.Setenv("ADA_RELAY_TLS_CERT", envCert)
	t.Setenv("ADA_RELAY_TLS_KEY", envKey)
	t.Setenv("ADA_RELAY_HEALTH_LISTEN", "127.0.0.1:19101")
	cfg, err = parseOptions([]string{"-config", cfgPath})
	if err != nil {
		t.Fatalf("环境变量覆盖失败: %v", err)
	}
	if cfg.Listen != "127.0.0.1:19100" || cfg.Token != "env-tok" || cfg.MaxRooms != 34 ||
		cfg.TLSCert != envCert || cfg.TLSKey != envKey || cfg.HealthListen != "127.0.0.1:19101" {
		t.Fatalf("环境变量未按预期覆盖: %+v", cfg)
	}

	// 命令行参数覆盖环境变量与配置。
	cfg, err = parseOptions([]string{"-config", cfgPath, "-listen", "127.0.0.1:19200", "-token", "flag-tok", "-max-rooms", "56", "-health-listen", "127.0.0.1:19201"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "127.0.0.1:19200" || cfg.Token != "flag-tok" || cfg.MaxRooms != 56 || cfg.HealthListen != "127.0.0.1:19201" {
		t.Fatalf("命令行未覆盖环境变量与配置: %+v", cfg)
	}
	if cfg.TLSCert != envCert || cfg.TLSKey != envKey {
		t.Fatalf("未通过命令行覆盖的 TLS 路径应沿用环境变量: %+v", cfg)
	}

	for name, body := range map[string]string{
		"未知字段":   `{"listen":"127.0.0.1:17900","maxRoom":1}`,
		"多个JSON": `{"listen":"127.0.0.1:17900"} {"listen":"127.0.0.1:17901"}`,
		"非对象":    `["127.0.0.1:17900"]`,
	} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "bad.json")
			if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := parseOptions([]string{"-config", p}); err == nil {
				t.Fatalf("非法配置应被拒绝: %s", body)
			}
		})
	}
	t.Setenv("ADA_RELAY_MAX_ROOMS", "many")
	if _, err := parseOptions(nil); err == nil || !strings.Contains(err.Error(), "ADA_RELAY_MAX_ROOMS") {
		t.Fatalf("非法环境变量房间上限应报错，实际 %v", err)
	}
}

func TestRelayPlainTCPHealthAndRoomLimit(t *testing.T) {
	clearRelayEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	out, errOut := &lockedBuffer{}, &lockedBuffer{}
	done := make(chan int, 1)
	const secret = "plain-secret"
	go func() {
		done <- run(ctx, []string{
			"-listen", "127.0.0.1:0", "-token", secret, "-max-rooms", "1", "-health-listen", "127.0.0.1:0",
		}, out, errOut)
	}()
	finished := false
	defer func() {
		if !finished {
			cancel()
		}
	}()
	addr := waitForPattern(t, out, `中继服务: tcp://([^\s]+)`)[1]
	healthAddr := waitForPattern(t, errOut, `健康检查: http://([^\s]+)/healthz`)[1]
	if !strings.Contains(errOut.String(), "明文 TCP") {
		t.Fatalf("明文模式应提示风险: %s", errOut.String())
	}

	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + healthAddr + "/healthz")
	if err != nil {
		t.Fatalf("健康检查请求失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"status":"ok"`) {
		t.Fatalf("健康检查响应不符: %d %s", resp.StatusCode, body)
	}
	postReq, _ := http.NewRequest(http.MethodPost, "http://"+healthAddr+"/readyz", nil)
	postResp, err := client.Do(postReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = postResp.Body.Close()
	if postResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST 健康检查应返回 405，实际 %d", postResp.StatusCode)
	}

	agent, err := hostrelay.DialAgent(ctx, addr, "room-a", secret)
	if err != nil {
		t.Fatalf("电脑端注册失败: %v", err)
	}
	defer agent.Close()
	if _, err := hostrelay.DialAgent(ctx, addr, "room-b", secret); err == nil {
		t.Fatal("超过 maxRooms 的新房间应被拒绝")
	} else {
		var re *hostrelay.Error
		if !errors.As(err, &re) || re.Code != hostrelay.CodeRoomLimit {
			t.Fatalf("应返回 room_limit，实际 %v", err)
		}
	}
	phone, err := hostrelay.DialClient(ctx, addr, "room-a", secret)
	if err != nil {
		t.Fatalf("手机端配对失败: %v", err)
	}
	defer phone.Close()
	if _, err := phone.Write([]byte("plain-ping\n")); err != nil {
		t.Fatal(err)
	}
	agentReader := bufio.NewReader(agent)
	if got := readRelayLine(t, agent, agentReader); got != "plain-ping" {
		t.Fatalf("电脑端收到 %q", got)
	}
	if _, err := agent.Write([]byte("plain-pong\n")); err != nil {
		t.Fatal(err)
	}
	if got := readRelayLine(t, phone, bufio.NewReader(phone)); got != "plain-pong" {
		t.Fatalf("手机端收到 %q", got)
	}

	cancel()
	finished = true
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("取消后应正常退出 0，实际 %d；err=%s", code, errOut.String())
		}
	case <-time.After(8 * time.Second):
		t.Fatal("中继未在取消后退出")
	}
	if !strings.Contains(out.String(), "已停止。") {
		t.Fatalf("正常退出应输出已停止: %s", out.String())
	}
	if strings.Contains(out.String(), secret) || strings.Contains(errOut.String(), secret) {
		t.Fatal("日志与输出不得泄露访问令牌")
	}
}

func readRelayLine(t *testing.T, conn interface{ SetDeadline(time.Time) error }, r *bufio.Reader) string {
	t.Helper()
	if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	line, err := r.ReadString('\n')
	if err != nil {
		t.Fatalf("读取中继帧失败: %v", err)
	}
	_ = conn.SetDeadline(time.Time{})
	return strings.TrimRight(line, "\r\n")
}

// writeRelayTestCert 写自签 PEM 到指定目录，并返回信任该证书的根池。
func writeRelayTestCert(t *testing.T, dir string) *x509.CertPool {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(filepath.Join(dir, "server.crt"), certPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "server.key"), keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(certPEM) {
		t.Fatal("测试证书无法加入根证书池")
	}
	return pool
}

func TestRelayTLSConfigAndEnvironment(t *testing.T) {
	clearRelayEnv(t)
	dir := t.TempDir()
	roots := writeRelayTestCert(t, dir)
	cfgPath := filepath.Join(dir, "relay.json")
	if err := os.WriteFile(cfgPath, []byte(`{"listen":"127.0.0.1:0","maxRooms":4,"tlsCert":"server.crt","tlsKey":"server.key"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADA_RELAY_CONFIG", cfgPath)
	t.Setenv("ADA_RELAY_TOKEN", "env-secret")

	ctx, cancel := context.WithCancel(context.Background())
	out, errOut := &lockedBuffer{}, &lockedBuffer{}
	done := make(chan int, 1)
	go func() { done <- run(ctx, nil, out, errOut) }()
	finished := false
	defer func() {
		if !finished {
			cancel()
		}
	}()
	addr := waitForPattern(t, out, `中继服务: tls://([^\s]+)`)[1]
	if strings.Contains(errOut.String(), "明文 TCP") {
		t.Fatalf("TLS 模式不应输出明文提示: %s", errOut.String())
	}

	dialTLS := func() (*tls.Conn, *bufio.Reader) {
		t.Helper()
		d := &net.Dialer{Timeout: 5 * time.Second}
		conn, err := tls.DialWithDialer(d, "tcp", addr, &tls.Config{RootCAs: roots, ServerName: "127.0.0.1", MinVersion: tls.VersionTLS12})
		if err != nil {
			t.Fatalf("TLS 拨号失败: %v", err)
		}
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		return conn, bufio.NewReader(conn)
	}
	agentConn, agentReader := dialTLS()
	defer agentConn.Close()
	if _, err := io.WriteString(agentConn, `{"relay":"agent","room":"tls-room","token":"env-secret"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	var reply hostrelay.Reply
	line, err := agentReader.ReadString('\n')
	if err != nil || json.Unmarshal([]byte(line), &reply) != nil || reply.Relay != hostrelay.ReplyOK {
		t.Fatalf("TLS 电脑端注册回应不符: %q err=%v reply=%+v", line, err, reply)
	}
	phoneConn, phoneReader := dialTLS()
	defer phoneConn.Close()
	if _, err := io.WriteString(phoneConn, `{"relay":"client","room":"tls-room","token":"env-secret"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	reply = hostrelay.Reply{}
	line, err = phoneReader.ReadString('\n')
	if err != nil || json.Unmarshal([]byte(line), &reply) != nil || reply.Relay != hostrelay.ReplyPaired {
		t.Fatalf("TLS 手机端配对回应不符: %q err=%v reply=%+v", line, err, reply)
	}
	if _, err := io.WriteString(phoneConn, "tls-ping\n"); err != nil {
		t.Fatal(err)
	}
	got, err := agentReader.ReadString('\n')
	if err != nil || strings.TrimSpace(got) != "tls-ping" {
		t.Fatalf("经 TLS 中继到电脑端的内容不符: %q err=%v", got, err)
	}
	if _, err := io.WriteString(agentConn, "tls-pong\n"); err != nil {
		t.Fatal(err)
	}
	got, err = phoneReader.ReadString('\n')
	if err != nil || strings.TrimSpace(got) != "tls-pong" {
		t.Fatalf("经 TLS 中继到手机端的内容不符: %q err=%v", got, err)
	}

	cancel()
	finished = true
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("TLS 中继取消后应正常退出 0，实际 %d；err=%s", code, errOut.String())
		}
	case <-time.After(8 * time.Second):
		t.Fatal("TLS 中继未在取消后退出")
	}
	if strings.Contains(out.String(), "env-secret") || strings.Contains(errOut.String(), "env-secret") {
		t.Fatal("TLS 模式输出不得泄露访问令牌")
	}
}
