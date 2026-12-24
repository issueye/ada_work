package relay

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"
)

// testTLSCert 生成仅用于本机测试的自签证书，返回服务端证书与可注入拨号端的根证书池。
func testTLSCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("生成测试密钥失败: %v", err)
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
		DNSNames:              []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("生成测试证书失败: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("序列化测试私钥失败: %v", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("加载测试证书失败: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(certPEM) {
		t.Fatal("测试根证书加入证书池失败")
	}
	return cert, pool
}

func startTestTLSRelay(t *testing.T, opts ServerOptions, cert tls.Certificate) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tlsLn := tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = ServeTCP(ctx, tlsLn, opts)
	}()
	t.Cleanup(func() {
		cancel()
		_ = tlsLn.Close()
		<-done
	})
	return tlsLn.Addr().String()
}

func TestNormalizeAddrKeepsTLS(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"tls://relay.example.com", "tls://relay.example.com:17900"},
		{"tls://relay.example.com:443", "tls://relay.example.com:443"},
		{"tls://127.0.0.1", "tls://127.0.0.1:17900"},
		{"tls://[::1]", "tls://[::1]:17900"},
		{"tcp://relay.example.com:18000", "relay.example.com:18000"},
	}
	for _, tc := range cases {
		got, err := NormalizeAddr(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("NormalizeAddr(%q) = %q, %v；期望 %q", tc.in, got, err, tc.want)
		}
	}
}

func TestDialTLSForwardsAndRequiresTrustedCertificate(t *testing.T) {
	cert, roots := testTLSCert(t)
	addr := startTestTLSRelay(t, ServerOptions{Token: "tls-tok"}, cert)
	target := "tls://" + addr
	ctx := context.Background()

	// 默认拨号走系统根证书：自签测试证书必须被拒绝，不能静默退化成明文。
	if _, err := DialAgent(ctx, target, "tls-room", "tls-tok"); err == nil || !strings.Contains(err.Error(), "TLS 握手失败") {
		t.Fatalf("未受信任的自签证书应导致 TLS 握手失败，实际 %v", err)
	}

	trust := &tls.Config{RootCAs: roots}
	agent, err := dialRoleTLS(ctx, target, RoleAgent, "tls-room", "tls-tok", trust)
	if err != nil {
		t.Fatalf("信任测试根证书后电脑端注册失败: %v", err)
	}
	defer agent.Close()
	client, err := dialRoleTLS(ctx, target, RoleClient, "tls-room", "tls-tok", trust)
	if err != nil {
		t.Fatalf("信任测试根证书后手机端接入失败: %v", err)
	}
	defer client.Close()

	if _, err := client.Write([]byte("tls-from-phone\n")); err != nil {
		t.Fatal(err)
	}
	if got := readLineEP(t, agent, bufio.NewReader(agent)); got != "tls-from-phone" {
		t.Fatalf("电脑端经 TLS 中继收到 %q", got)
	}
	if _, err := agent.Write([]byte("tls-from-pc\n")); err != nil {
		t.Fatal(err)
	}
	if got := readLineEP(t, client, bufio.NewReader(client)); got != "tls-from-pc" {
		t.Fatalf("手机端经 TLS 中继收到 %q", got)
	}
	var re *Error
	if _, err := dialRoleTLS(ctx, target, RoleClient, "tls-room", "bad", trust); !errors.As(err, &re) || re.Code != CodeBadToken {
		t.Fatalf("TLS 内仍须执行中继令牌校验，实际 %v", err)
	}
}
