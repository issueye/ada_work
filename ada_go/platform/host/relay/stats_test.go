package relay

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRelaySnapshotAndHTTPStats(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	created := make(chan *Server, 1)
	go func() {
		_ = ServeTCP(ctx, ln, ServerOptions{
			Token: "rtok",
			OnServerCreated: func(s *Server) {
				created <- s
			},
		})
	}()
	t.Cleanup(func() {
		cancel()
		_ = ln.Close()
	})
	var srv *Server
	select {
	case srv = <-created:
	case <-time.After(2 * time.Second):
		t.Fatal("OnServerCreated 未回调")
	}

	agentEP, err := DialAgent(ctx, ln.Addr().String(), "stat-room", "rtok")
	if err != nil {
		t.Fatal(err)
	}
	defer agentEP.Close()
	c1EP, err := DialClient(ctx, ln.Addr().String(), "stat-room", "rtok")
	if err != nil {
		t.Fatal(err)
	}
	defer c1EP.Close()
	c2EP, err := DialClient(ctx, ln.Addr().String(), "stat-room", "rtok")
	if err != nil {
		t.Fatal(err)
	}
	defer c2EP.Close()

	// c1 发起一个 prompt 请求（电脑端不回复，保持 PendingRPC=1，同时 active=c1）。
	go func() {
		_, _ = c1EP.Write([]byte(`{"v":1,"id":"c-1","m":"session.prompt","p":{"sessionId":"s"}}` + "\n"))
	}()

	var snap RelaySnapshot
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		snap = srv.Snapshot()
		if len(snap.Rooms) == 1 && snap.Rooms[0].ClientCount == 2 && snap.Rooms[0].PendingRPC == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if snap.RoomCount != 1 || snap.OnlineRooms != 1 || snap.AgentTotal != 1 || snap.ClientTotal != 2 {
		t.Fatalf("快照汇总不对: %+v", snap)
	}
	ri := snap.Rooms[0]
	if ri.Name != "stat-room" || !ri.AgentOnline || ri.Agent == nil || ri.Agent.RemoteAddr == "" {
		t.Fatalf("房间或电脑端信息缺失: %+v", ri)
	}
	targets := 0
	for _, c := range ri.Clients {
		if c.Loopback == false {
			t.Errorf("127.0.0.1 测试连接应标记为回环: %+v", c)
		}
		if c.IsRevTarget {
			targets++
			if c.ID != ri.Clients[0].ID {
				t.Errorf("只有发起 prompt 的 c1 应是反向请求目标: %+v", ri.Clients)
			}
		}
	}
	if targets != 1 {
		t.Fatalf("反向请求目标应有且只有一个，实际 %d", targets)
	}

	// HTTP 快照接口输出合法 JSON，且拒绝非 GET 方法。
	req := httptest.NewRequest(http.MethodGet, "/api/rooms", nil)
	rec := httptest.NewRecorder()
	srv.ServeSnapshotHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP 状态码: %d", rec.Code)
	}
	var viaHTTP RelaySnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &viaHTTP); err != nil || viaHTTP.ClientTotal != 2 {
		t.Fatalf("HTTP 快照解析失败: %v %s", err, rec.Body.String())
	}
	rec2 := httptest.NewRecorder()
	srv.ServeSnapshotHTTP(rec2, httptest.NewRequest(http.MethodPost, "/api/rooms", nil))
	if rec2.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST 应返回 405，实际 %d", rec2.Code)
	}
}
