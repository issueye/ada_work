package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// The network test of 我的: a few HTTPS requests, off the main thread, to
// show that the app can reach the internet and how long it takes. It
// answers the question a phone user asks first when something breaks:
// is it the app or the network?

// probe is one request of the test.
type probe struct {
	// Name names it in the results, as "mygo.run".
	Name string
	// URL is what it asks for.
	URL string
	// Parse reads the body to what the row says under the name, such as
	// "出口 IP 1.2.3.4". Its error fails the probe.
	Parse func(body []byte) (string, error)
}

// probeResult is what one probe got.
type probeResult struct {
	Name    string
	OK      bool
	Status  int
	Latency time.Duration
	Detail  string
	Err     string
}

// defaultProbes are the three the app tests: this framework's own site (a
// plain page), a JSON API that tells the public address, and an exchange
// rate the ledger could use. They are hosts of their own, so one of them
// failing says where the way out is cut.
var defaultProbes = []probe{
	{Name: "mygo.run", URL: "https://mygo.run/zh/docs/mobile/building"},
	{Name: "api.ipify.org", URL: "https://api.ipify.org?format=json", Parse: parseAddress},
	{Name: "api.frankfurter.app", URL: "https://api.frankfurter.app/latest?from=CNY&to=USD", Parse: parseRate},
}

func parseAddress(body []byte) (string, error) {
	var v struct {
		IP string `json:"ip"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return "", err
	}
	if v.IP == "" {
		return "", errors.New("没有地址")
	}
	return "出口 IP " + v.IP, nil
}

func parseRate(body []byte) (string, error) {
	var v struct {
		Date  string             `json:"date"`
		Rates map[string]float64 `json:"rates"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return "", err
	}
	usd, ok := v.Rates["USD"]
	if !ok {
		return "", errors.New("没有 USD 的汇率")
	}
	return fmt.Sprintf("1 CNY ≈ $%.4f · %s", usd, v.Date), nil
}

// runProbes runs the probes at once, each bounded by ctx.
func runProbes(ctx context.Context, hc *http.Client, probes []probe) []probeResult {
	out := make([]probeResult, len(probes))
	var wg sync.WaitGroup
	for i, p := range probes {
		i, p := i, p
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = hit(ctx, hc, p)
		}()
	}
	wg.Wait()
	return out
}

func hit(ctx context.Context, hc *http.Client, p probe) probeResult {
	r := probeResult{Name: p.Name}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.URL, nil)
	if err != nil {
		r.Err = shortErr(err)
		return r
	}
	start := time.Now()
	resp, err := hc.Do(req)
	if err != nil {
		r.Latency = time.Since(start)
		r.Err = shortErr(err)
		return r
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	r.Latency = time.Since(start)
	r.Status = resp.StatusCode
	if err != nil {
		r.Err = shortErr(err)
		return r
	}
	if resp.StatusCode != http.StatusOK {
		r.Err = "HTTP " + resp.Status
		return r
	}
	r.OK = true
	if p.Parse != nil {
		detail, err := p.Parse(body)
		if err != nil {
			r.OK = false
			r.Err = "看不懂响应: " + shortErr(err)
			return r
		}
		r.Detail = detail
	}
	return r
}

// shortErr keeps an error to what the list of results can show: the cause
// of a transport error, without the URL that the row already shows.
func shortErr(err error) string {
	msg := err.Error()
	if i := strings.Index(msg, `": `); i >= 0 && strings.HasPrefix(msg, "Get ") {
		msg = msg[i+3:]
	}
	msg = strings.ReplaceAll(msg, "context deadline exceeded", "超时")
	msg = strings.ReplaceAll(msg, "no such host", "域名解析失败")
	msg = strings.ReplaceAll(msg, "connection refused", "连接被拒绝")
	if len([]rune(msg)) > 90 {
		msg = string([]rune(msg)[:90]) + "…"
	}
	return msg
}
