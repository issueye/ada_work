package relay

// stats.go 提供中继房间与连接客户端的只读快照，供本机健康端口上的 /api/rooms 接口查询。
// 该快照只读内存状态（持 s.mu 做浅拷贝后立即释放），不碰网络写锁，不影响转发性能。

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"time"
)

// PeerInfo 是一个连接端（电脑端或客户端）的连接信息。
type PeerInfo struct {
	ID          string    `json:"id"`                    // 客户端序号（如 "3"），电脑端固定 "agent"
	Label       string    `json:"label"`                 // 展示标签（如 "#3" / "电脑端"）
	RemoteAddr  string    `json:"remoteAddr"`            // 对端 IP:端口
	Loopback    bool      `json:"loopback"`              // 是否本机回环连接（如服务器本机的网页桥接）
	ConnectedAt time.Time `json:"connectedAt"`           // 接入时间
	LastActive  time.Time `json:"lastActive"`            // 最近一次向中继发来帧的时间
	InFrames    int64     `json:"inFrames"`              // 中继从该端收到的帧数
	OutFrames   int64     `json:"outFrames"`             // 中继发给该端的帧数
	IsRevTarget bool      `json:"isRevTarget,omitempty"` // 是否当前权限/提问等反向请求的目标客户端
}

// RoomInfo 是一个房间的实时信息。
type RoomInfo struct {
	Name           string     `json:"name"`
	AgentOnline    bool       `json:"agentOnline"`     // 电脑端是否在线
	Agent          *PeerInfo  `json:"agent,omitempty"` // 电脑端连接信息（在线时非空）
	ClientCount    int        `json:"clientCount"`
	Clients        []PeerInfo `json:"clients"`        // 当前房间全部客户端；无客户端时为空数组
	PendingRPC     int        `json:"pendingRpc"`     // 等待电脑端回包的客户端请求数
	PendingReverse int        `json:"pendingReverse"` // 等待客户端回答的权限/提问反向请求数
}

// RelaySnapshot 是中继整体与全部房间的快照。
type RelaySnapshot struct {
	UptimeSec   int64      `json:"uptimeSec"`
	RoomCount   int        `json:"roomCount"`   // 当前房间表中的房间数（含只有电脑端或临时保留的房间）
	OnlineRooms int        `json:"onlineRooms"` // 电脑端在线的房间数
	AgentTotal  int        `json:"agentTotal"`  // 在线电脑端总数
	ClientTotal int        `json:"clientTotal"` // 所有房间的客户端连接总数
	Rooms       []RoomInfo `json:"rooms"`
}

func isLoopbackAddr(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func agentPeerInfo(a *agentSide) *PeerInfo {
	if a == nil {
		return nil
	}
	return &PeerInfo{
		ID:          "agent",
		Label:       "电脑端",
		RemoteAddr:  a.conn.RemoteAddr().String(),
		Loopback:    isLoopbackAddr(a.conn.RemoteAddr().String()),
		ConnectedAt: a.connectedAt,
		LastActive:  time.Unix(0, a.lastActive.Load()),
		InFrames:    a.inFrames.Load(),
		OutFrames:   a.outFrames.Load(),
	}
}

// Snapshot 返回当前中继的房间与客户端连接快照。
func (s *Server) Snapshot() RelaySnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := RelaySnapshot{
		Rooms: make([]RoomInfo, 0, len(s.rooms)),
	}
	if !s.startedAt.IsZero() {
		out.UptimeSec = int64(time.Since(s.startedAt).Seconds())
	}
	for _, rm := range s.rooms {
		ri := RoomInfo{
			Name:           rm.name,
			AgentOnline:    rm.agent != nil,
			Clients:        make([]PeerInfo, 0, len(rm.clients)),
			PendingRPC:     len(rm.upReqs),
			PendingReverse: len(rm.revReqs),
		}
		if rm.agent != nil {
			ri.Agent = agentPeerInfo(rm.agent)
			out.AgentTotal++
		}
		if ri.AgentOnline {
			out.OnlineRooms++
		}
		target := s.targetClientLocked(rm)
		clients := s.clientSnapshotLocked(rm)
		sort.Slice(clients, func(i, j int) bool { return clients[i].seq < clients[j].seq })
		for _, c := range clients {
			isTarget := target == c
			p := PeerInfo{
				ID:          strconv.FormatUint(c.seq, 10),
				Label:       fmt.Sprintf("#%d", c.seq),
				RemoteAddr:  c.conn.RemoteAddr().String(),
				Loopback:    isLoopbackAddr(c.conn.RemoteAddr().String()),
				ConnectedAt: c.connectedAt,
				LastActive:  time.Unix(0, c.lastActive.Load()),
				InFrames:    c.inFrames.Load(),
				OutFrames:   c.outFrames.Load(),
				IsRevTarget: isTarget,
			}
			ri.Clients = append(ri.Clients, p)
		}
		ri.ClientCount = len(ri.Clients)
		out.ClientTotal += ri.ClientCount
		out.Rooms = append(out.Rooms, ri)
	}
	sort.Slice(out.Rooms, func(i, j int) bool { return out.Rooms[i].Name < out.Rooms[j].Name })
	out.RoomCount = len(out.Rooms)
	return out
}

// ServeSnapshotHTTP 把房间/客户端快照写成 JSON 响应（由调用方负责监听与访问控制）。
func (s *Server) ServeSnapshotHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET")
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(s.Snapshot())
}
