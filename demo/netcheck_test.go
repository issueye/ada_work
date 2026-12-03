package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The probes answer as the sites do, without the sites: status codes,
// bodies the parsers read, and the time each took.
func TestRunProbes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/address":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"ip":"203.0.113.7"}`)
		case "/rate":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"amount":1.0,"base":"CNY","date":"2026-12-03","rates":{"USD":0.1412}}`)
		case "/missing":
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, "no such page")
		case "/slow":
			select {
			case <-time.After(150 * time.Millisecond):
			case <-r.Context().Done():
			}
		}
	}))
	defer srv.Close()

	results := runProbes(context.Background(), srv.Client(), []probe{
		{Name: "page", URL: srv.URL + "/address", Parse: parseAddress},
		{Name: "rate", URL: srv.URL + "/rate", Parse: parseRate},
		{Name: "404", URL: srv.URL + "/missing"},
		{Name: "slow", URL: srv.URL + "/slow"},
	})
	if len(results) != 4 {
		t.Fatalf("%d results for 4 probes", len(results))
	}
	for _, r := range results {
		if r.Latency <= 0 {
			t.Errorf("%s took no time", r.Name)
		}
	}
	if !results[0].OK || results[0].Status != 200 || results[0].Detail != "出口 IP 203.0.113.7" {
		t.Errorf("address probe %+v", results[0])
	}
	if !results[1].OK || results[1].Detail != "1 CNY ≈ $0.1412 · 2026-12-03" {
		t.Errorf("rate probe %+v", results[1])
	}
	if results[2].OK || results[2].Err != "HTTP 404 Not Found" {
		t.Errorf("404 probe %+v", results[2])
	}
	if !results[3].OK || results[3].Latency < 150*time.Millisecond {
		t.Errorf("slow probe %+v", results[3])
	}
}

// A request the context gives up on fails with the cause, not an endless
// wait.
func TestProbeTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(300 * time.Millisecond):
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	results := runProbes(ctx, srv.Client(), []probe{{Name: "slow", URL: srv.URL}})
	if results[0].OK || results[0].Err == "" {
		t.Fatalf("the timed out probe answered %+v", results[0])
	}
	if results[0].Err != "超时" {
		t.Errorf("the failure says %q, want 超时", results[0].Err)
	}
}

// The section of 我的 shows what the last test got, and how many of the
// probes answered.
func TestNetworkSection(t *testing.T) {
	a := newApp()
	a.haptics = false
	a.tab = 2
	a.net.known, a.net.online = true, true
	a.net.at = time.Date(2026, 12, 3, 23, 12, 46, 0, time.Local)
	a.net.results = []probeResult{
		{Name: "api.ipify.org", OK: true, Status: 200, Latency: 653 * time.Millisecond, Detail: "出口 IP 203.0.113.7"},
		{Name: "api.frankfurter.app", Err: "超时", Latency: time.Second},
	}
	tt := ui.NewTester(a.view, 400, 820)
	if !tt.HasText("1/2 成功 · 23:12:46") {
		t.Errorf("the last test is not summed up: %q", tt.Texts())
	}
	if !tt.HasText("出口 IP 203.0.113.7") || !tt.HasText("超时") {
		t.Errorf("the results are missing: %q", tt.Texts())
	}
	if !tt.HasText("在线 · 不计量") {
		t.Errorf("the network state is missing: %q", tt.Texts())
	}
}

// A wrong body fails the probe rather than showing nonsense.
func TestParseGarbage(t *testing.T) {
	if _, err := parseAddress([]byte("<html>")); err == nil {
		t.Error("parseAddress read HTML as an address")
	}
	if _, err := parseRate([]byte(`{"rates":{"EUR":0.86}}`)); err == nil {
		t.Error("parseRate read no USD rate")
	}
}

// TestLiveNetwork asks the real sites, and is off unless asked for: go test
// -run TestLiveNetwork with DEMO_LIVE_NET=1.
func TestLiveNetwork(t *testing.T) {
	if os.Getenv("DEMO_LIVE_NET") == "" {
		t.Skip("set DEMO_LIVE_NET=1 to test the real endpoints")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	results := runProbes(ctx, &http.Client{Timeout: 10 * time.Second}, defaultProbes)
	ok := 0
	for _, r := range results {
		if r.OK {
			ok++
			t.Logf("%s: %d in %d ms %s", r.Name, r.Status, r.Latency.Milliseconds(), r.Detail)
		} else {
			t.Logf("%s: %s", r.Name, r.Err)
		}
	}
	if ok == 0 {
		t.Fatalf("none of the %d endpoints answered; is this machine online?", len(results))
	}
}
