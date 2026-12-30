package rpc

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hacrubin/hacbox/core-daemon/internal/cloudsync"
	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	"github.com/hacrubin/hacbox/core-daemon/internal/store"
	"github.com/hacrubin/hacbox/core-shared/topology"
)

func wireTestTrafficStore(s *Server) {
	if s.traffic == nil {
		s.traffic = store.OpenTrafficStore(s.dataDir)
	}
	s.traffic.SetProfileLookup(func(id int64) (store.NodeMeta, bool) {
		p, ok := s.store.GetProfile(id)
		if !ok {
			return store.NodeMeta{}, false
		}
		return store.NodeMetaFromProfile(p), true
	})
}

func TestHandleSyncPullRemapsAndTombstonesCollidingNodeTraffic(t *testing.T) {
	s := newTestRPCServer(t)
	s.state = model.StateStopped
	wireTestTrafficStore(s)

	// Local state has two nodes in group 1:
	// - ID 10 ("Old Tokyo", VLESS) -> will be deleted by remote backup, and remote reuses ID 10 for unrelated "New US"
	// - ID 20 ("HK-Keep", TROJAN) -> matches remote ID 30 ("HK-Keep", TROJAN)
	g1 := model.ProxyGroup{ID: 1, Name: "MainSub", Type: model.GroupSubscription, SubscriptionUrl: "https://sub.example.test/main"}
	p10 := model.ProxyProfile{
		ID: 10, GroupID: 1, Name: "Old Tokyo", Protocol: model.ProtocolVLESS,
		Config: model.ProxyConfig{Protocol: model.ProtocolVLESS, Server: "jp-old.example.test", ServerPort: 443, UUID: "11111111-1111-1111-1111-111111111111"},
	}
	p20 := model.ProxyProfile{
		ID: 20, GroupID: 1, Name: "HK-Keep", Protocol: model.ProtocolTrojan,
		Config: model.ProxyConfig{Protocol: model.ProtocolTrojan, Server: "hk-keep.example.test", ServerPort: 443, Password: "secret-hk-password"},
	}
	if err := s.store.ReplaceSyncedState(
		s.store.Settings(),
		[]model.ProxyGroup{g1},
		[]model.ProxyProfile{p10, p20},
		s.store.Rules(),
		s.store.PolicyGroups(),
		s.store.RoutingProfiles(),
		s.store.CustomRuleSets(),
	); err != nil {
		t.Fatalf("seed local synced state: %v", err)
	}

	now := time.Now()
	s.traffic.Record(now.AddDate(0, 0, -1), []model.AppTrafficDelta{
		{App: "chrome.exe", ProfileID: 10, ProxyUp: 1000, ProxyDown: 2000},
		{App: "chrome.exe", ProfileID: 20, ProxyUp: 5000, ProxyDown: 9000},
	})
	s.traffic.Record(now, []model.AppTrafficDelta{
		{App: "chrome.exe", ProfileID: 10, ProxyUp: 300, ProxyDown: 400},
	})
	if err := s.traffic.Flush(); err != nil {
		t.Fatalf("flush initial traffic: %v", err)
	}

	// Remote backup reuses ID 10 for unrelated "New US" (SHADOWSOCKS) and assigns ID 30 to "HK-Keep".
	remoteState := cloudsync.SyncState{
		Settings: model.DefaultAppSettings(),
		Groups:   []model.ProxyGroup{g1},
		Profiles: []model.ProxyProfile{
			{
				ID: 10, GroupID: 1, Name: "New US", Protocol: model.ProtocolShadowsocks,
				Config: model.ProxyConfig{Protocol: model.ProtocolShadowsocks, Server: "us-new.example.test", ServerPort: 8388, Method: "aes-256-gcm", Password: "us-password"},
			},
			{
				ID: 30, GroupID: 1, Name: "HK-Keep", Protocol: model.ProtocolTrojan,
				Config: model.ProxyConfig{Protocol: model.ProtocolTrojan, Server: "hk-keep.example.test", ServerPort: 443, Password: "secret-hk-password"},
			},
		},
	}
	payload, _, err := cloudsync.DefaultEngine().ComposePushPayload(
		remoteState,
		nil,
		[]string{cloudsync.ModuleSubscriptions},
		"windows",
	)
	if err != nil {
		t.Fatalf("compose payload: %v", err)
	}
	encoded, err := cloudsync.EncodeEnvelope(payload, "")
	if err != nil {
		t.Fatalf("encode envelope: %v", err)
	}

	dav := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(encoded)
	}))
	defer dav.Close()

	if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.SyncProvider = cloudsync.ProviderWebDAV
		st.WebdavUrl = dav.URL + "/dav/"
		st.SyncFileName = "hacbox-sync-v1.json"
	}); err != nil {
		t.Fatalf("configure webdav: %v", err)
	}

	if _, err := s.handleSyncPull([]string{cloudsync.ModuleSubscriptions}); err != nil {
		t.Fatalf("handleSyncPull failed: %v", err)
	}

	// Reopen from disk to prove reconciliation was also flushed durably.
	reopened := store.OpenTrafficStore(s.dataDir)
	week := reopened.Query("week", now)

	if _, exists := week.Nodes[10]; exists {
		t.Fatalf("reused ID 10 (New US) wrongly inherited Old Tokyo's traffic: %+v", week.Nodes[10])
	}
	hk, ok := week.Nodes[30]
	if !ok || hk.TxBytes != 5000 || hk.RxBytes != 9000 || hk.ProfileName != "HK-Keep" || hk.Protocol != "TROJAN" {
		t.Fatalf("expected HK-Keep remapped to 30 with full bytes & metadata, got ok=%v row=%+v (all=%+v)", ok, hk, week.Nodes)
	}
	var foundTombstone bool
	for id, row := range week.Nodes {
		if id < 0 {
			foundTombstone = true
			if row.ProfileName != "Old Tokyo" || row.Protocol != "VLESS" || row.TxBytes != 1300 || row.RxBytes != 2400 {
				t.Fatalf("unexpected Old Tokyo tombstone id=%d row=%+v", id, row)
			}
		}
	}
	if !foundTombstone {
		t.Fatalf("expected Old Tokyo archived under negative tombstone ID, got %+v", week.Nodes)
	}
}

func TestProfileDeleteGroupDeleteDedupAndStartupBackfillPreserveNodeMetadata(t *testing.T) {
	s := newTestRPCServer(t)
	s.state = model.StateStopped

	g1, err := s.store.CreateGroup(model.ProxyGroup{Name: "Group-1", Type: model.GroupManual})
	if err != nil {
		t.Fatal(err)
	}
	g2, err := s.store.CreateGroup(model.ProxyGroup{Name: "Group-2", Type: model.GroupManual})
	if err != nil {
		t.Fatal(err)
	}
	pDel, err := s.store.SaveProfile(model.ProxyProfile{
		GroupID: g1.ID, Name: "Single-Delete", Protocol: model.ProtocolVLESS,
		Config: model.ProxyConfig{Protocol: model.ProtocolVLESS, Server: "del1.example.test", ServerPort: 443, UUID: "22222222-2222-2222-2222-222222222222"},
	})
	if err != nil {
		t.Fatal(err)
	}
	pGrpDel, err := s.store.SaveProfile(model.ProxyProfile{
		GroupID: g2.ID, Name: "Group-Delete-Node", Protocol: model.ProtocolHysteria2,
		Config: model.ProxyConfig{Protocol: model.ProtocolHysteria2, Server: "grpdel.example.test", ServerPort: 443, Password: "pw"},
	})
	if err != nil {
		t.Fatal(err)
	}
	pKeep, err := s.store.SaveProfile(model.ProxyProfile{
		GroupID: g1.ID, Name: "Keep-Live", Protocol: model.ProtocolSOCKS5, LatencyMs: 25,
		Config: model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: 1080},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Simulate pre-fix traffic file without metadata snapshots, then restart Server to verify startup lazy backfill.
	rawStore := store.OpenTrafficStore(s.dataDir)
	now := time.Now()
	rawStore.Record(now, []model.AppTrafficDelta{
		{App: "app.exe", ProfileID: pDel.ID, ProxyUp: 100, ProxyDown: 200},
		{App: "app.exe", ProfileID: pGrpDel.ID, ProxyUp: 300, ProxyDown: 400},
		{App: "app.exe", ProfileID: pKeep.ID, ProxyUp: 50, ProxyDown: 60},
	})
	if err := rawStore.Flush(); err != nil {
		t.Fatal(err)
	}

	restarted, err := NewServer(s.dataDir, "", "")
	if err != nil {
		t.Fatalf("NewServer startup backfill failed: %v", err)
	}
	defer restarted.Shutdown()

	dayBefore := restarted.traffic.Query("day", now)
	if dayBefore.Nodes[pKeep.ID].ProfileName != "Keep-Live" || dayBefore.Nodes[pKeep.ID].Protocol != "SOCKS5" {
		t.Fatalf("startup backfill did not stamp Keep-Live: %+v", dayBefore.Nodes[pKeep.ID])
	}

	// Delete single profile -> tombstoned with preserved name + protocol.
	delRaw, _ := json.Marshal(map[string]int64{"profileId": pDel.ID})
	if _, err := restarted.dispatch("profile/delete", delRaw); err != nil {
		t.Fatalf("profile/delete failed: %v", err)
	}

	// Delete group 2 -> its profile is tombstoned with preserved name + protocol.
	grpRaw, _ := json.Marshal(map[string]int64{"groupId": g2.ID})
	if _, err := restarted.dispatch("group/delete", grpRaw); err != nil {
		t.Fatalf("group/delete failed: %v", err)
	}

	dayAfter := store.OpenTrafficStore(s.dataDir).Query("day", now)
	if _, ok := dayAfter.Nodes[pDel.ID]; ok {
		t.Fatalf("deleted profile %d should not remain positive", pDel.ID)
	}
	if _, ok := dayAfter.Nodes[pGrpDel.ID]; ok {
		t.Fatalf("deleted group profile %d should not remain positive", pGrpDel.ID)
	}
	seen := map[string]model.NodeTrafficTotal{}
	for id, row := range dayAfter.Nodes {
		if id < 0 {
			seen[row.ProfileName] = row
		}
	}
	if got := seen["Single-Delete"]; got.Protocol != "VLESS" || got.TxBytes != 100 || got.RxBytes != 200 {
		t.Fatalf("expected Single-Delete tombstone preserved, got %+v (all=%+v)", got, dayAfter.Nodes)
	}
	if got := seen["Group-Delete-Node"]; got.Protocol != "HYSTERIA2" || got.TxBytes != 300 || got.RxBytes != 400 {
		t.Fatalf("expected Group-Delete-Node tombstone preserved, got %+v (all=%+v)", got, dayAfter.Nodes)
	}
}

func TestPolicyModeSubscriptionRefreshReloadsRunningCoreWhenNodesChange(t *testing.T) {
	s, pg, first, _ := newPolicySelectionServer(t, "")
	wireTestTrafficStore(s)
	// Scope global Policy Group "Main" to ALL subscriptions (empty SourceGroupIds + IncludeAllNodes)
	// so refreshing a second subscription ("own") participates in the active compiled topology even
	// while SelectedProfileId stays in group 1.
	pg.SourceGroupIds = nil
	if _, err := s.store.SavePolicyGroup(pg); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	subBody := "socks5://127.0.0.1:1091#Own-Node-A\nsocks5://127.0.0.1:1092#Own-Node-B\n"
	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		body := subBody
		mu.Unlock()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(body))
	}))
	defer subSrv.Close()

	// Create a second NODES_ONLY subscription ("own") and populate it via refresh so its stored
	// ProxyConfig defaults match parser output identically.
	ownGroup, err := s.store.CreateGroup(model.ProxyGroup{
		Name:            "own",
		Type:            model.GroupSubscription,
		SubscriptionUrl: subSrv.URL + "/own",
		ImportMode:      "NODES_ONLY",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.refreshSubscriptionGroup(ownGroup); err != nil {
		t.Fatalf("initial refreshSubscriptionGroup failed: %v", err)
	}
	var oldOwnA, oldOwnB model.ProxyProfile
	for _, p := range s.store.Profiles() {
		if p.GroupID != ownGroup.ID {
			continue
		}
		switch p.Name {
		case "Own-Node-A":
			oldOwnA = p
		case "Own-Node-B":
			oldOwnB = p
		}
	}
	if oldOwnA.ID <= 0 || oldOwnB.ID <= 0 {
		t.Fatalf("expected Own-Node-A and Own-Node-B after initial import, got A=%+v B=%+v", oldOwnA, oldOwnB)
	}
	if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.PolicyGroupsEnabled = true
		st.SelectedProfileId = first.ID
		st.SelectedGroupId = first.GroupID
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.startCore(); err != nil {
		t.Fatalf("startCore failed: %v", err)
	}
	defer s.stopCore()

	// 1. Unchanged refresh MUST NOT churn IDs or reload the running core.
	genUnchanged := s.runtimeGen
	if _, err := s.refreshSubscriptionGroup(ownGroup); err != nil {
		t.Fatalf("unchanged refreshSubscriptionGroup failed: %v", err)
	}
	if s.runtimeGen != genUnchanged {
		t.Fatalf("unchanged subscription refresh reloaded core: gen %d -> %d", genUnchanged, s.runtimeGen)
	}
	if _, ok := s.store.GetProfile(oldOwnA.ID); !ok {
		t.Fatalf("unchanged refresh churned profile ID %d", oldOwnA.ID)
	}

	// Record traffic on oldOwnB before removing it via refresh to also verify tombstone snapshotting!
	now := time.Now()
	s.traffic.Record(now, []model.AppTrafficDelta{
		{App: "app.exe", ProfileID: oldOwnB.ID, ProxyUp: 77, ProxyDown: 88},
	})

	// 2. Changed refresh (removes Own-Node-B, adds Own-Node-C) MUST reload running core in Policy Group mode
	//    even though SelectedProfileId is in a DIFFERENT group, leaving zero stale old node_* tags!
	mu.Lock()
	subBody = "socks5://127.0.0.1:1091#Own-Node-A\nsocks5://127.0.0.1:1093#Own-Node-C\n"
	mu.Unlock()

	genBeforeChange := s.runtimeGen
	if _, err := s.refreshSubscriptionGroup(ownGroup); err != nil {
		t.Fatalf("changed refreshSubscriptionGroup failed: %v", err)
	}
	if s.runtimeGen == genBeforeChange {
		t.Fatalf("changed subscription refresh in Policy Group mode failed to reload running core (gen stayed %d)", genBeforeChange)
	}

	var newOwnCID int64
	for _, p := range s.store.Profiles() {
		if p.GroupID == ownGroup.ID && p.Name == "Own-Node-C" {
			newOwnCID = p.ID
		}
	}
	if newOwnCID <= 0 {
		t.Fatal("expected Own-Node-C in store after refresh")
	}

	snap := s.stateSnapshot()
	foundNewC := false
	for _, g := range snap.RuntimeGroups {
		if slices.Contains(g.All, topology.NodeTag(oldOwnB.ID)) {
			t.Fatalf("stale removed tag %s remained in runtimeGroups after Policy Group refresh: %+v", topology.NodeTag(oldOwnB.ID), g.All)
		}
		if slices.Contains(g.All, topology.NodeTag(newOwnCID)) {
			foundNewC = true
		}
	}
	if !foundNewC {
		t.Fatalf("new node tag %s missing from runtimeGroups after Policy Group refresh: %+v", topology.NodeTag(newOwnCID), snap.RuntimeGroups)
	}

	// Removed Own-Node-B traffic must be archived under a negative tombstone with preserved name & protocol.
	day := store.OpenTrafficStore(s.dataDir).Query("day", now)
	if _, ok := day.Nodes[oldOwnB.ID]; ok {
		t.Fatalf("removed subscription node %d should not remain positive in traffic store", oldOwnB.ID)
	}
	foundRemovedTomb := false
	for id, row := range day.Nodes {
		if id < 0 && strings.EqualFold(row.ProfileName, "Own-Node-B") && row.Protocol == "SOCKS5" && row.TxBytes == 77 && row.RxBytes == 88 {
			foundRemovedTomb = true
		}
	}
	if !foundRemovedTomb {
		t.Fatalf("expected Own-Node-B archived as negative tombstone after subscription refresh, got %+v", day.Nodes)
	}
}

func startLocalSOCKS5ConnectRelay(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
				var hdr [2]byte
				if _, err := io.ReadFull(conn, hdr[:]); err != nil || hdr[0] != 5 {
					return
				}
				methods := make([]byte, int(hdr[1]))
				if _, err := io.ReadFull(conn, methods); err != nil {
					return
				}
				if _, err := conn.Write([]byte{5, 0}); err != nil {
					return
				}
				var req [4]byte
				if _, err := io.ReadFull(conn, req[:]); err != nil || req[0] != 5 || req[1] != 1 {
					return
				}
				var host string
				switch req[3] {
				case 1:
					var ip [4]byte
					if _, err := io.ReadFull(conn, ip[:]); err != nil {
						return
					}
					host = net.IP(ip[:]).String()
				case 3:
					var l [1]byte
					if _, err := io.ReadFull(conn, l[:]); err != nil {
						return
					}
					dom := make([]byte, int(l[0]))
					if _, err := io.ReadFull(conn, dom); err != nil {
						return
					}
					host = string(dom)
				case 4:
					var ip [16]byte
					if _, err := io.ReadFull(conn, ip[:]); err != nil {
						return
					}
					host = net.IP(ip[:]).String()
				default:
					return
				}
				var portBuf [2]byte
				if _, err := io.ReadFull(conn, portBuf[:]); err != nil {
					return
				}
				port := int(binary.BigEndian.Uint16(portBuf[:]))
				dst, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 3*time.Second)
				if err != nil {
					_, _ = conn.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
					return
				}
				defer dst.Close()
				_ = dst.SetDeadline(time.Now().Add(5 * time.Second))
				if _, err := conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
					return
				}
				done := make(chan struct{}, 2)
				go func() { _, _ = io.Copy(dst, conn); done <- struct{}{} }()
				go func() { _, _ = io.Copy(conn, dst); done <- struct{}{} }()
				<-done
			}(c)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func sendTrafficThroughMixedProxy(t *testing.T, mixedPort int, targetURL string) {
	t.Helper()
	proxyURL, err := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", mixedPort))
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:             http.ProxyURL(proxyURL),
			DisableKeepAlives: true,
		},
		Timeout: 5 * time.Second,
	}
	resp, err := client.Get(targetURL)
	if err != nil {
		t.Fatalf("proxy HTTP GET %s failed: %v", targetURL, err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected proxy HTTP status %d", resp.StatusCode)
	}
}

func TestHandleSyncPullRunningCoreReusesDeletedIDAndGatesSettle(t *testing.T) {
	s := newTestRPCServer(t)
	wireTestTrafficStore(s)

	relayOld := startLocalSOCKS5ConnectRelay(t)
	relayNew := startLocalSOCKS5ConnectRelay(t)
	relayKeep := startLocalSOCKS5ConnectRelay(t)
	payloadBytes := strings.Repeat("hacbox-live-traffic-payload-", 32)
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, payloadBytes)
	}))
	defer targetSrv.Close()

	g1 := model.ProxyGroup{ID: 1, Name: "MainSub", Type: model.GroupSubscription, SubscriptionUrl: "https://sub.example.test/main"}
	p10 := model.ProxyProfile{
		ID: 10, GroupID: 1, Name: "Old Tokyo", Protocol: model.ProtocolSOCKS5,
		Config: model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: relayOld},
	}
	p20 := model.ProxyProfile{
		ID: 20, GroupID: 1, Name: "HK-Keep", Protocol: model.ProtocolSOCKS5,
		Config: model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: relayKeep},
	}
	st := s.store.Settings()
	st.OutboundMode = "GLOBAL"
	st.PolicyGroupsEnabled = false
	st.SelectedGroupId = 1
	st.SelectedProfileId = 10
	if err := s.store.ReplaceSyncedState(
		st,
		[]model.ProxyGroup{g1},
		[]model.ProxyProfile{p10, p20},
		s.store.Rules(),
		s.store.PolicyGroups(),
		s.store.RoutingProfiles(),
		s.store.CustomRuleSets(),
	); err != nil {
		t.Fatalf("seed local state: %v", err)
	}
	if err := s.startCore(); err != nil {
		t.Fatalf("startCore failed: %v", err)
	}
	defer s.stopCore()

	now := time.Now()
	s.traffic.Record(now, []model.AppTrafficDelta{
		{App: "browser.exe", ProfileID: 10, ProxyUp: 1000, ProxyDown: 2000},
		{App: "browser.exe", ProfileID: 20, ProxyUp: 5000, ProxyDown: 9000},
	})
	if err := s.traffic.Flush(); err != nil {
		t.Fatal(err)
	}

	// Remote backup deletes Old Tokyo (10), reuses ID 10 for Brand New US (different port), and moves HK-Keep 20 -> 30.
	remoteState := cloudsync.SyncState{
		Settings: model.DefaultAppSettings(),
		Groups:   []model.ProxyGroup{g1},
		Profiles: []model.ProxyProfile{
			{
				ID: 10, GroupID: 1, Name: "Brand New US", Protocol: model.ProtocolSOCKS5,
				Config: model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: relayNew},
			},
			{
				ID: 30, GroupID: 1, Name: "HK-Keep", Protocol: model.ProtocolSOCKS5,
				Config: model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: relayKeep},
			},
		},
	}
	remotePayload, _, err := cloudsync.DefaultEngine().ComposePushPayload(
		remoteState, nil, []string{cloudsync.ModuleSubscriptions}, "windows",
	)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := cloudsync.EncodeEnvelope(remotePayload, "")
	if err != nil {
		t.Fatal(err)
	}
	dav := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(encoded)
	}))
	defer dav.Close()
	if _, err := s.store.UpdateSettings(func(next *model.AppSettings) {
		next.SyncProvider = cloudsync.ProviderWebDAV
		next.WebdavUrl = dav.URL + "/dav/"
		next.SyncFileName = "hacbox-sync-v1.json"
	}); err != nil {
		t.Fatal(err)
	}

	// During the exact window between startCoreWithOptionsLocked (new core live!) and commit(false),
	// push real traffic through the NEW core (reused ID 10 = Brand New US) AND trigger settleTrafficSnapshot.
	// The gate MUST prevent settling new-core deltas against pre-commit s.store ("Old Tokyo").
	var hookRan atomic.Bool
	mixedPort := s.store.Settings().MixedPort
	s.onBeforeStagedCommitHook = func() {
		hookRan.Store(true)
		sendTrafficThroughMixedProxy(t, mixedPort, targetSrv.URL)
		_ = s.settleTrafficSnapshot(now, true, true)
	}
	defer func() { s.onBeforeStagedCommitHook = nil }()

	genBefore := s.runtimeGen
	if _, err := s.handleSyncPull([]string{cloudsync.ModuleSubscriptions}); err != nil {
		t.Fatalf("handleSyncPull failed: %v", err)
	}
	if !hookRan.Load() || s.runtimeGen <= genBefore {
		t.Fatalf("expected live core reload during sync pull: hookRan=%v gen %d -> %d", hookRan.Load(), genBefore, s.runtimeGen)
	}

	// Settle the buffered hook-window traffic, plus generate additional post-commit traffic on Brand New US (ID 10).
	if err := s.settleTrafficSnapshot(now, true, true); err != nil {
		t.Fatal(err)
	}
	sendTrafficThroughMixedProxy(t, mixedPort, targetSrv.URL)
	if err := s.settleTrafficSnapshot(now, true, true); err != nil {
		t.Fatal(err)
	}

	day := store.OpenTrafficStore(s.dataDir).Query("day", now)
	newUS, ok := day.Nodes[10]
	if !ok || newUS.RxBytes == 0 || newUS.ProfileName != "Brand New US" || newUS.Protocol != "SOCKS5" {
		t.Fatalf("expected Brand New US (ID 10) to receive new-core traffic cleanly, got ok=%v row=%+v (all=%+v)", ok, newUS, day.Nodes)
	}
	hk, ok := day.Nodes[30]
	if !ok || hk.TxBytes != 5000 || hk.RxBytes != 9000 || hk.ProfileName != "HK-Keep" {
		t.Fatalf("expected HK-Keep remapped to 30, got ok=%v row=%+v", ok, hk)
	}
	var foundOldTokyo bool
	for id, row := range day.Nodes {
		if id < 0 && row.ProfileName == "Old Tokyo" {
			foundOldTokyo = true
			if row.TxBytes != 1000 || row.RxBytes != 2000 {
				t.Fatalf("new-core Brand New US traffic leaked onto Old Tokyo tombstone %d: got %+v, want tx=1000 rx=2000", id, row)
			}
		}
	}
	if !foundOldTokyo {
		t.Fatalf("Old Tokyo tombstone missing: %+v", day.Nodes)
	}
}

func TestHandleSyncPullRunningCoreSwapsIDsNoInvertedTraffic(t *testing.T) {
	s := newTestRPCServer(t)
	wireTestTrafficStore(s)

	relayA := startLocalSOCKS5ConnectRelay(t)
	relayB := startLocalSOCKS5ConnectRelay(t)
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, strings.Repeat("swap-ok-", 64))
	}))
	defer targetSrv.Close()

	g1 := model.ProxyGroup{ID: 1, Name: "SwapSub", Type: model.GroupSubscription, SubscriptionUrl: "https://sub.example.test/swap"}
	pA := model.ProxyProfile{
		ID: 10, GroupID: 1, Name: "Node-A", Protocol: model.ProtocolSOCKS5,
		Config: model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: relayA},
	}
	pB := model.ProxyProfile{
		ID: 11, GroupID: 1, Name: "Node-B", Protocol: model.ProtocolSOCKS5,
		Config: model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: relayB},
	}
	st := s.store.Settings()
	st.OutboundMode = "GLOBAL"
	st.PolicyGroupsEnabled = false
	st.SelectedGroupId = 1
	st.SelectedProfileId = 10
	if err := s.store.ReplaceSyncedState(
		st,
		[]model.ProxyGroup{g1},
		[]model.ProxyProfile{pA, pB},
		s.store.Rules(),
		s.store.PolicyGroups(),
		s.store.RoutingProfiles(),
		s.store.CustomRuleSets(),
	); err != nil {
		t.Fatal(err)
	}
	if err := s.startCore(); err != nil {
		t.Fatal(err)
	}
	defer s.stopCore()

	now := time.Now()
	s.traffic.Record(now, []model.AppTrafficDelta{
		{App: "app.exe", ProfileID: 10, ProxyUp: 100, ProxyDown: 200},
		{App: "app.exe", ProfileID: 11, ProxyUp: 300, ProxyDown: 400},
	})
	if err := s.traffic.Flush(); err != nil {
		t.Fatal(err)
	}

	// Remote backup SWAPS IDs 10 <-> 11: Node-B becomes 10, Node-A becomes 11.
	remoteA := pA
	remoteA.ID = 11
	remoteB := pB
	remoteB.ID = 10
	remoteState := cloudsync.SyncState{
		Settings: model.DefaultAppSettings(),
		Groups:   []model.ProxyGroup{g1},
		Profiles: []model.ProxyProfile{remoteB, remoteA},
	}
	remotePayload, _, err := cloudsync.DefaultEngine().ComposePushPayload(
		remoteState, nil, []string{cloudsync.ModuleSubscriptions}, "windows",
	)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := cloudsync.EncodeEnvelope(remotePayload, "")
	if err != nil {
		t.Fatal(err)
	}
	dav := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(encoded)
	}))
	defer dav.Close()
	if _, err := s.store.UpdateSettings(func(next *model.AppSettings) {
		next.SyncProvider = cloudsync.ProviderWebDAV
		next.WebdavUrl = dav.URL + "/dav/"
		next.SyncFileName = "hacbox-sync-v1.json"
	}); err != nil {
		t.Fatal(err)
	}

	genBefore := s.runtimeGen
	if _, err := s.handleSyncPull([]string{cloudsync.ModuleSubscriptions}); err != nil {
		t.Fatalf("handleSyncPull swap failed: %v", err)
	}
	if s.runtimeGen <= genBefore {
		t.Fatalf("expected core reload on ID swap, gen stayed %d", genBefore)
	}
	if s.store.Settings().SelectedProfileId != 11 {
		t.Fatalf("expected SelectedProfileId remapped to Node-A (11), got %d", s.store.Settings().SelectedProfileId)
	}

	// Send real live traffic through the restarted core (which routes via Node-A = ID 11).
	sendTrafficThroughMixedProxy(t, s.store.Settings().MixedPort, targetSrv.URL)
	if err := s.settleTrafficSnapshot(now, true, true); err != nil {
		t.Fatal(err)
	}

	day := store.OpenTrafficStore(s.dataDir).Query("day", now)
	nodeA := day.Nodes[11]
	nodeB := day.Nodes[10]
	if nodeA.ProfileName != "Node-A" || nodeA.RxBytes <= 200 {
		t.Fatalf("Node-A (now ID 11) did not receive post-swap live traffic (inverted redirects?): A=%+v B=%+v", nodeA, nodeB)
	}
	if nodeB.ProfileName != "Node-B" || nodeB.TxBytes != 300 || nodeB.RxBytes != 400 {
		t.Fatalf("Node-B (now ID 10) wrongly absorbed Node-A traffic after swap: A=%+v B=%+v", nodeA, nodeB)
	}
}

func TestBackupImportReconcilesTrafficAndPreventsIDReuseCollision(t *testing.T) {
	s := newTestRPCServer(t)
	wireTestTrafficStore(s)

	relayOld := startLocalSOCKS5ConnectRelay(t)
	relayKeep := startLocalSOCKS5ConnectRelay(t)
	relayNew := startLocalSOCKS5ConnectRelay(t)

	g1 := model.ProxyGroup{ID: 1, Name: "LocalGroup", Type: model.GroupManual}
	p1 := model.ProxyProfile{
		ID: 1, GroupID: 1, Name: "Local-Old-Tokyo", Protocol: model.ProtocolSOCKS5,
		Config: model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: relayOld},
	}
	p2 := model.ProxyProfile{
		ID: 2, GroupID: 1, Name: "Surviving-HK", Protocol: model.ProtocolSOCKS5,
		Config: model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: relayKeep},
	}
	st := s.store.Settings()
	st.OutboundMode = "GLOBAL"
	st.PolicyGroupsEnabled = false
	st.SelectedGroupId = 1
	st.SelectedProfileId = 1
	if err := s.store.ReplaceSyncedState(
		st,
		[]model.ProxyGroup{g1},
		[]model.ProxyProfile{p1, p2},
		s.store.Rules(),
		s.store.PolicyGroups(),
		s.store.RoutingProfiles(),
		s.store.CustomRuleSets(),
	); err != nil {
		t.Fatal(err)
	}
	if err := s.startCore(); err != nil {
		t.Fatal(err)
	}
	defer s.stopCore()

	now := time.Now()
	s.traffic.Record(now.AddDate(0, 0, -1), []model.AppTrafficDelta{
		{App: "chrome.exe", ProfileID: 1, ProxyUp: 110, ProxyDown: 220},
		{App: "chrome.exe", ProfileID: 2, ProxyUp: 330, ProxyDown: 440},
		{App: "chrome.exe", ProfileID: 497, ProxyUp: 55, ProxyDown: 66}, // legacy orphan
	})
	if err := s.traffic.Flush(); err != nil {
		t.Fatal(err)
	}

	// Build a valid backup JSON via an isolated temporary store:
	// - ID 1 is reused by an UNRELATED profile ("Imported-New-US")
	// - ID 5 is the surviving profile ("Surviving-HK", matching old ID 2)
	// - ID 497 reuses the legacy orphan ID for an UNRELATED profile ("Imported-New-UK")
	backupStore, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bSt := st
	bSt.SelectedProfileId = 1
	if err := backupStore.ReplaceSyncedState(
		bSt,
		[]model.ProxyGroup{{ID: 1, Name: "BackupGroup", Type: model.GroupManual}},
		[]model.ProxyProfile{
			{
				ID: 1, GroupID: 1, Name: "Imported-New-US", Protocol: model.ProtocolSOCKS5,
				Config: model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: relayNew},
			},
			{
				ID: 5, GroupID: 1, Name: "Surviving-HK", Protocol: model.ProtocolSOCKS5,
				Config: model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: relayKeep},
			},
			{
				ID: 497, GroupID: 1, Name: "Imported-New-UK", Protocol: model.ProtocolTrojan,
				Config: model.ProxyConfig{Protocol: model.ProtocolTrojan, Server: "uk-backup.example.test", ServerPort: 443, Password: "pw"},
			},
		},
		backupStore.Rules(),
		backupStore.PolicyGroups(),
		backupStore.RoutingProfiles(),
		backupStore.CustomRuleSets(),
	); err != nil {
		t.Fatal(err)
	}
	backupJSON, err := backupStore.ExportBackupJSON()
	if err != nil {
		t.Fatal(err)
	}

	raw, _ := json.Marshal(map[string]string{"json": backupJSON})
	if _, err := s.dispatch("backup/import", raw); err != nil {
		t.Fatalf("backup/import failed: %v", err)
	}

	// Post-import traffic on reused ID 1 ("Imported-New-US") must land on ID 1, NOT Local-Old-Tokyo's tombstone!
	s.traffic.Record(now, []model.AppTrafficDelta{
		{App: "chrome.exe", ProfileID: 1, ProxyUp: 12, ProxyDown: 34},
	})
	if err := s.traffic.Flush(); err != nil {
		t.Fatal(err)
	}

	week := store.OpenTrafficStore(s.dataDir).Query("week", now)
	if got := week.Nodes[1]; got.TxBytes != 12 || got.RxBytes != 34 || got.ProfileName != "Imported-New-US" {
		t.Fatalf("reused backup ID 1 wrongly inherited Local-Old-Tokyo traffic or misrouted post-import bytes: %+v", got)
	}
	if _, exists := week.Nodes[497]; exists {
		t.Fatalf("reused backup ID 497 wrongly inherited legacy orphan traffic: %+v", week.Nodes[497])
	}
	if got := week.Nodes[5]; got.TxBytes != 330 || got.RxBytes != 440 || got.ProfileName != "Surviving-HK" {
		t.Fatalf("expected Surviving-HK remapped 2 -> 5 with full history, got %+v", got)
	}
	var foundOldTokyo, foundOrphan bool
	for id, row := range week.Nodes {
		if id >= 0 {
			continue
		}
		if row.ProfileName == "Local-Old-Tokyo" && row.TxBytes == 110 && row.RxBytes == 220 {
			foundOldTokyo = true
		} else if row.ProfileName == "" && row.TxBytes == 55 && row.RxBytes == 66 {
			foundOrphan = true
		}
	}
	if !foundOldTokyo || !foundOrphan {
		t.Fatalf("expected Local-Old-Tokyo and legacy orphan 497 archived as tombstones, got %+v", week.Nodes)
	}
}
