package store

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
)

func TestUnreadableHistoryIsNotReplacedOnFlush(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hacbox-traffic.json")
	// A directory also fails ReadFile when tests run as an administrator.
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	ts := OpenTrafficStore(dir)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	ts.Record(time.Now(), []model.AppTrafficDelta{{App: "demo", ProxyDown: 10}})
	if err := ts.Flush(); err == nil {
		t.Fatal("flush should preserve history after a failed read")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unexpected replacement: %v", err)
	}
}

func TestTrafficStoreDayWeekMonthPersistenceAndReset(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 16, 14, 30, 0, 0, time.Local)

	ts := OpenTrafficStore(dir)
	ts.Record(now.AddDate(0, 0, -10), []model.AppTrafficDelta{
		{App: "chrome.exe", ProxyDown: 5000, ProxyUp: 500},
	})
	ts.Record(now.AddDate(0, 0, -2), []model.AppTrafficDelta{
		{App: "chrome.exe", ProxyDown: 2000, DirectDown: 1000},
		{App: "WeChat.exe", DirectDown: 4000, DirectUp: 300},
	})
	ts.Record(now, []model.AppTrafficDelta{
		{App: "chrome.exe", ProxyDown: 1200, ProxyUp: 300},
		{App: "", DirectDown: 800},
	})
	if err := ts.Flush(); err != nil {
		t.Fatalf("Flush failed: %v", err)
	}

	reopened := OpenTrafficStore(dir)
	day := reopened.Query("day", now)
	if day.TotalBytes != 2300 {
		t.Fatalf("day total = %d, want 2300", day.TotalBytes)
	}
	if len(day.Buckets) != 24 || day.Buckets[14].TotalBytes != 2300 {
		t.Fatalf("expected 24 hourly buckets with 2300 at hour 14, got len=%d h14=%d", len(day.Buckets), day.Buckets[14].TotalBytes)
	}
	if len(day.Apps) != 2 || day.Apps[0].Label != "chrome" || day.Apps[0].TotalBytes != 1500 {
		t.Fatalf("unexpected day apps: %+v", day.Apps)
	}

	week := reopened.Query("week", now)
	if week.TotalBytes != 2300+2000+1000+4000+300 {
		t.Fatalf("week total = %d, want 9600", week.TotalBytes)
	}
	if len(week.Buckets) != 7 {
		t.Fatalf("expected 7 week buckets, got %d", len(week.Buckets))
	}

	month := reopened.Query("month", now)
	if month.TotalBytes != 9600+5500 {
		t.Fatalf("month total = %d, want 15100", month.TotalBytes)
	}
	if len(month.Buckets) != 30 {
		t.Fatalf("expected 30 month buckets, got %d", len(month.Buckets))
	}
	if month.Apps[0].Label != "chrome" || month.Apps[0].TotalBytes != 10000 {
		t.Fatalf("unexpected month top app: %+v", month.Apps[0])
	}

	if err := reopened.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	afterReset := OpenTrafficStore(dir).Query("month", now)
	if afterReset.TotalBytes != 0 || len(afterReset.Apps) != 0 {
		t.Fatalf("expected zero traffic after reset, got %+v", afterReset)
	}
}

func TestTrafficStoreDomainsPersistenceCapAndReset(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 16, 15, 0, 0, 0, time.Local)
	ts := OpenTrafficStore(dir)

	deltas := make([]model.DomainTrafficDelta, 0, 140)
	for i := 1; i <= 140; i++ {
		deltas = append(deltas, model.DomainTrafficDelta{
			Domain:    fmt.Sprintf("site%03d.example.com", i),
			ProxyDown: int64(i * 100),
			DirectUp:  int64(i * 10),
		})
	}
	ts.RecordDomains(now, deltas)
	if err := ts.Flush(); err != nil {
		t.Fatalf("Flush domains failed: %v", err)
	}

	reopened := OpenTrafficStore(dir)
	day := reopened.Query("day", now)
	if len(day.Domains) != 50 {
		t.Fatalf("expected top 50 domains returned, got %d", len(day.Domains))
	}
	if day.Domains[0].Domain != "site140.example.com" || day.Domains[0].TotalBytes != 140*110 {
		t.Fatalf("unexpected top domain: %+v", day.Domains[0])
	}
	if err := reopened.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	after := OpenTrafficStore(dir).Query("day", now)
	if len(after.Domains) != 0 {
		t.Fatalf("expected zero domains after reset, got %d", len(after.Domains))
	}
}

func TestTrafficStoreConcurrentFlushAndProxyDomainPreservation(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 16, 16, 0, 0, 0, time.Local)
	ts := OpenTrafficStore(dir)

	// 1) Concurrent flushes must never collide on temp file or fail on Windows.
	var wg sync.WaitGroup
	errCh := make(chan error, 100)
	for g := 0; g < 2; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				ts.Record(now, []model.AppTrafficDelta{{App: fmt.Sprintf("app%d.exe", id), ProxyDown: 100}})
				if err := ts.Flush(); err != nil {
					errCh <- err
				}
			}
		}(g)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent Flush failed: %v", err)
	}

	// 2) 55 large direct-only domains must not evict a proxy-only domain from Query results.
	var doms []model.DomainTrafficDelta
	for i := 1; i <= 55; i++ {
		doms = append(doms, model.DomainTrafficDelta{
			Domain:     fmt.Sprintf("direct%02d.cn", i),
			DirectDown: int64(100000 + i*1000),
		})
	}
	doms = append(doms, model.DomainTrafficDelta{
		Domain:    "proxy-only.example.org",
		ProxyDown: 500,
	})
	ts.RecordDomains(now, doms)
	res := ts.Query("day", now)
	foundProxy := false
	for _, d := range res.Domains {
		if d.Domain == "proxy-only.example.org" && d.ProxyDown == 500 {
			foundProxy = true
			break
		}
	}
	if !foundProxy {
		t.Fatalf("expected proxy-only.example.org to be preserved despite 55 larger direct domains")
	}
}

func TestTrafficStoreResetFailurePreservesMemoryAndDisk(t *testing.T) {
	dir := t.TempDir()
	ts := OpenTrafficStore(dir)
	now := time.Now()
	ts.Record(now, []model.AppTrafficDelta{
		{App: "demo.exe", ProxyDown: 500},
	})
	if err := ts.Flush(); err != nil {
		t.Fatalf("initial flush: %v", err)
	}
	// Replace destination path with a non-empty directory or point filePath at an unwriteable subdir
	// so os.Rename fails deterministically across platforms.
	ts.mu.Lock()
	origPath := ts.filePath
	ts.filePath = filepath.Join(dir, "missing-subdir", "hacbox-traffic.json")
	ts.mu.Unlock()

	if err := ts.Reset(); err == nil {
		t.Fatalf("expected Reset to fail when target path cannot be written")
	}
	// Restore original path and ensure in-memory data + subsequent Flush still preserve 500 bytes.
	ts.mu.Lock()
	ts.filePath = origPath
	ts.mu.Unlock()

	got := ts.Query("day", now)
	if got.ProxyDown != 500 {
		t.Fatalf("expected in-memory ProxyDown=500 after failed Reset, got %d", got.ProxyDown)
	}
	if err := ts.Flush(); err != nil {
		t.Fatalf("flush after failed reset: %v", err)
	}
	reopened := OpenTrafficStore(dir)
	if reopened.Query("day", now).ProxyDown != 500 {
		t.Fatalf("expected persisted ProxyDown=500 after failed Reset + Flush, got %d", reopened.Query("day", now).ProxyDown)
	}
}

func TestTrafficStoreNodeMetaStampBackfillAndMultiDayAggregation(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)

	ts := OpenTrafficStore(dir)
	// Legacy pre-fix day with empty metadata on node 10, and an older named row on node 20.
	ts.Record(now.AddDate(0, 0, -3), []model.AppTrafficDelta{
		{App: "browser.exe", ProfileID: 10, ProxyUp: 100, ProxyDown: 200},
		{App: "browser.exe", ProfileID: 20, ProxyUp: 50, ProxyDown: 150},
	})
	live := map[int64]NodeMeta{
		10: {Name: "Tokyo-Old", Protocol: "VLESS"},
		20: {Name: "HK-Old", Protocol: "TROJAN"},
	}
	ts.SetProfileLookup(func(id int64) (NodeMeta, bool) {
		m, ok := live[id]
		return m, ok
	})
	ts.Record(now.AddDate(0, 0, -1), []model.AppTrafficDelta{
		{App: "browser.exe", ProfileID: 20, ProxyUp: 10, ProxyDown: 20},
	})
	// Rename node 20 today; multi-day query MUST prefer the latest non-empty name ("HK-Latest").
	live[20] = NodeMeta{Name: "HK-Latest", Protocol: "HYSTERIA2"}
	ts.Record(now, []model.AppTrafficDelta{
		{App: "browser.exe", ProfileID: 20, ProxyUp: 40, ProxyDown: 60},
	})

	// Startup lazy backfill fills missing metadata on node 10 without overwriting node 20's historical snapshots.
	changed := ts.BackfillNodeMetadata([]model.ProxyProfile{
		{ID: 10, Name: "Tokyo-Backfilled", Protocol: model.ProtocolVLESS},
		{ID: 20, Name: "HK-Backfilled-Should-Not-Overwrite", Protocol: model.ProtocolVMESS},
	})
	if !changed {
		t.Fatal("expected startup BackfillNodeMetadata to report changed=true for node 10")
	}
	if err := ts.Flush(); err != nil {
		t.Fatalf("Flush failed: %v", err)
	}

	reopened := OpenTrafficStore(dir)
	week := reopened.Query("week", now)
	n10 := week.Nodes[10]
	if n10.TxBytes != 100 || n10.RxBytes != 200 || n10.ProfileName != "Tokyo-Backfilled" || n10.Protocol != "VLESS" {
		t.Fatalf("unexpected node 10 week aggregate: %+v", n10)
	}
	n20 := week.Nodes[20]
	if n20.TxBytes != 100 || n20.RxBytes != 230 || n20.ProfileName != "HK-Latest" || n20.Protocol != "HYSTERIA2" {
		t.Fatalf("expected latest non-empty metadata on node 20, got %+v", n20)
	}
}

func TestTrafficStoreReconcileSyncedNodesRemapAndIDReuseCollision(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 20, 14, 0, 0, 0, time.Local)
	ts := OpenTrafficStore(dir)

	// Record traffic across 2 days for:
	// - ID 10: Old Tokyo (will be deleted; remote reuses ID 10 for unrelated New US!)
	// - ID 20: HK-Keep (remaps to ID 30!)
	// - ID 30: Old SG (will be deleted AND its ID 30 is the remap target of ID 20!)
	// - ID 497: legacy pre-fix orphan not in beforeProfiles (remote reuses ID 497!)
	ts.Record(now.AddDate(0, 0, -2), []model.AppTrafficDelta{
		{App: "app.exe", ProfileID: 10, ProxyUp: 100, ProxyDown: 200},
		{App: "app.exe", ProfileID: 20, ProxyUp: 500, ProxyDown: 1000},
		{App: "app.exe", ProfileID: 30, ProxyUp: 70, ProxyDown: 80},
		{App: "app.exe", ProfileID: 497, ProxyUp: 11, ProxyDown: 22},
	})
	ts.Record(now, []model.AppTrafficDelta{
		{App: "app.exe", ProfileID: 10, ProxyUp: 300, ProxyDown: 400},
	})

	beforeProfiles := []model.ProxyProfile{
		{ID: 10, Name: "Old Tokyo", Protocol: model.ProtocolVLESS},
		{ID: 20, Name: "HK-Keep", Protocol: model.ProtocolTrojan},
		{ID: 30, Name: "Old SG", Protocol: model.ProtocolHysteria2},
	}
	afterProfiles := []model.ProxyProfile{
		{ID: 10, Name: "Brand New US", Protocol: model.ProtocolShadowsocks},
		{ID: 30, Name: "HK-Keep", Protocol: model.ProtocolTrojan},
		{ID: 497, Name: "Brand New UK", Protocol: model.ProtocolVLESS},
	}
	confirmed := map[int64]int64{20: 30}
	remap := map[int64]int64{20: 30}
	staleIDs := map[int64]struct{}{10: {}, 30: {}}
	validNewIDs := map[int64]struct{}{10: {}, 30: {}, 497: {}}

	ts.ReconcileSyncedNodes(beforeProfiles, afterProfiles, confirmed, remap, staleIDs, validNewIDs)

	// Late delta for old deleted ID 10 arriving before BeginSession must route to Old Tokyo's tombstone,
	// NEVER onto Brand New US (positive ID 10).
	ts.Record(now, []model.AppTrafficDelta{
		{App: "app.exe", ProfileID: 10, ProxyUp: 5, ProxyDown: 6},
	})
	if err := ts.Flush(); err != nil {
		t.Fatalf("Flush failed: %v", err)
	}

	reopened := OpenTrafficStore(dir)
	week := reopened.Query("week", now)

	// 1. Brand New US (10) and Brand New UK (497) must NOT inherit any old traffic.
	if _, exists := week.Nodes[10]; exists {
		t.Fatalf("ID reuse collision! New node 10 inherited old traffic: %+v", week.Nodes[10])
	}
	if _, exists := week.Nodes[497]; exists {
		t.Fatalf("ID reuse collision! New node 497 inherited legacy orphan traffic: %+v", week.Nodes[497])
	}

	// 2. HK-Keep remapped cleanly to 30 without absorbing Old SG's bytes.
	hk := week.Nodes[30]
	if hk.TxBytes != 500 || hk.RxBytes != 1000 || hk.ProfileName != "HK-Keep" || hk.Protocol != "TROJAN" {
		t.Fatalf("unexpected remapped HK-Keep row at 30: %+v", hk)
	}

	// 3. Old Tokyo (across 2 days + late delta), Old SG, and legacy orphan 497 must each have ONE stable negative tombstone ID.
	var tokyoID, sgID, legacyID int64
	negCount := 0
	for id, row := range week.Nodes {
		if id >= 0 {
			continue
		}
		negCount++
		switch row.ProfileName {
		case "Old Tokyo":
			tokyoID = id
			if row.TxBytes != 405 || row.RxBytes != 606 || row.Protocol != "VLESS" {
				t.Fatalf("unexpected Old Tokyo tombstone totals: %+v", row)
			}
		case "Old SG":
			sgID = id
			if row.TxBytes != 70 || row.RxBytes != 80 || row.Protocol != "HYSTERIA2" {
				t.Fatalf("unexpected Old SG tombstone totals: %+v", row)
			}
		case "":
			legacyID = id
			if row.TxBytes != 11 || row.RxBytes != 22 {
				t.Fatalf("unexpected legacy orphan tombstone totals: %+v", row)
			}
		default:
			t.Fatalf("unexpected tombstone entry id=%d: %+v", id, row)
		}
	}
	if negCount != 3 || tokyoID >= 0 || sgID >= 0 || legacyID >= 0 {
		t.Fatalf("expected 3 distinct negative tombstones, got count=%d tokyo=%d sg=%d legacy=%d nodes=%+v", negCount, tokyoID, sgID, legacyID, week.Nodes)
	}

	// Confirm Old Tokyo's day-2 and today rows share the EXACT same negative tombstone ID.
	dayToday := reopened.Query("day", now)
	if todayTokyo, ok := dayToday.Nodes[tokyoID]; !ok || todayTokyo.TxBytes != 305 || todayTokyo.RxBytes != 406 {
		t.Fatalf("expected today's Old Tokyo row under same tombstone %d, got %+v", tokyoID, dayToday.Nodes)
	}
}

func TestTrafficStoreArchiveDeletedAndSubscriptionReconcile(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 20, 16, 0, 0, 0, time.Local)
	ts := OpenTrafficStore(dir)

	ts.Record(now.AddDate(0, 0, -1), []model.AppTrafficDelta{
		{App: "app.exe", ProfileID: 1, ProxyUp: 100, ProxyDown: 200},
		{App: "app.exe", ProfileID: 2, ProxyUp: 300, ProxyDown: 400},
		{App: "app.exe", ProfileID: 3, ProxyUp: 50, ProxyDown: 60},
	})
	ts.Record(now, []model.AppTrafficDelta{
		{App: "app.exe", ProfileID: 3, ProxyUp: 25, ProxyDown: 35},
	})

	// 1. Delete profile 3 -> archived to single negative tombstone across both days with metadata snapshot.
	beforeDelete := []model.ProxyProfile{
		{ID: 1, Name: "Keep-A", Protocol: model.ProtocolVLESS},
		{ID: 2, Name: "Dup-A", Protocol: model.ProtocolVLESS},
		{ID: 3, Name: "Deleted-C", Protocol: model.ProtocolTUIC},
	}
	ts.ArchiveDeletedNodes(beforeDelete, map[int64]bool{3: true})
	week := ts.Query("week", now)
	if _, ok := week.Nodes[3]; ok {
		t.Fatalf("deleted profile 3 should not remain positive: %+v", week.Nodes)
	}
	var deletedTomb int64
	for id, row := range week.Nodes {
		if id < 0 {
			deletedTomb = id
			if row.ProfileName != "Deleted-C" || row.Protocol != "TUIC" || row.TxBytes != 75 || row.RxBytes != 95 {
				t.Fatalf("unexpected archived Deleted-C row: %+v", row)
			}
		}
	}
	if deletedTomb >= 0 {
		t.Fatalf("expected negative tombstone for Deleted-C, got %+v", week.Nodes)
	}

	// 2. Deduplicate profile 2 into surviving profile 1 -> bytes sum cleanly regardless of map order.
	beforeDedup := []model.ProxyProfile{
		{ID: 1, Name: "Keep-A", Protocol: model.ProtocolVLESS},
		{ID: 2, Name: "Dup-A", Protocol: model.ProtocolVLESS},
	}
	afterDedup := []model.ProxyProfile{
		{ID: 1, Name: "Keep-A", Protocol: model.ProtocolVLESS},
	}
	ts.ReconcileSubscriptionNodes(beforeDedup, afterDedup, map[int64]int64{2: 1}, map[int64]bool{2: true})
	week = ts.Query("week", now)
	if _, ok := week.Nodes[2]; ok {
		t.Fatalf("deduplicated profile 2 should have merged into 1: %+v", week.Nodes)
	}
	merged := week.Nodes[1]
	if merged.TxBytes != 400 || merged.RxBytes != 600 || merged.ProfileName != "Keep-A" || merged.Protocol != "VLESS" {
		t.Fatalf("unexpected deduplicated merged node 1: %+v", merged)
	}
	// Earlier tombstone must remain untouched!
	if tomb := week.Nodes[deletedTomb]; tomb.ProfileName != "Deleted-C" || tomb.TxBytes != 75 {
		t.Fatalf("earlier tombstone mutated unexpectedly: %+v", tomb)
	}
}

func TestTrafficStoreMultiStepRedirectsComposition(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)

	t.Run("tombstone_reuse_then_move_or_delete_keeps_original_tombstone", func(t *testing.T) {
		ts := OpenTrafficStore(t.TempDir())
		ts.Record(now, []model.AppTrafficDelta{
			{App: "app.exe", ProfileID: 10, ProxyUp: 100, ProxyDown: 200},
		})

		// Pull #1 (no restart): deletes Old Tokyo (10 -> -1) and reuses ID 10 for New US.
		before1 := []model.ProxyProfile{{ID: 10, Name: "Old Tokyo", Protocol: model.ProtocolVLESS}}
		after1 := []model.ProxyProfile{{ID: 10, Name: "New US", Protocol: model.ProtocolShadowsocks}}
		ts.ReconcileSyncedNodes(before1, after1, map[int64]int64{}, nil, nil, nil)

		var oldTokyoTomb int64
		for id, row := range ts.Query("day", now).Nodes {
			if id < 0 && row.ProfileName == "Old Tokyo" {
				oldTokyoTomb = id
			}
		}
		if oldTokyoTomb >= 0 {
			t.Fatalf("expected Old Tokyo tombstone after Pull #1, got %+v", ts.Query("day", now).Nodes)
		}

		// Pull #2 (still no restart): moves New US from 10 -> 20.
		after2 := []model.ProxyProfile{{ID: 20, Name: "New US", Protocol: model.ProtocolShadowsocks}}
		ts.ReconcileSyncedNodes(after1, after2, map[int64]int64{10: 20}, map[int64]int64{10: 20}, nil, nil)

		// Late delta from the still-running core for original ID 10 (Old Tokyo) MUST stay on oldTokyoTomb, NEVER move to 20!
		ts.Record(now, []model.AppTrafficDelta{
			{App: "app.exe", ProfileID: 10, ProxyUp: 15, ProxyDown: 25},
		})
		day := ts.Query("day", now)
		if _, exists := day.Nodes[20]; exists {
			t.Fatalf("Pull #2 clobbered redirect 10->%d into 10->20! node 20 got: %+v", oldTokyoTomb, day.Nodes[20])
		}
		if got := day.Nodes[oldTokyoTomb]; got.TxBytes != 115 || got.RxBytes != 225 || got.ProfileName != "Old Tokyo" {
			t.Fatalf("expected Old Tokyo tombstone %d to receive late delta, got %+v (all=%+v)", oldTokyoTomb, got, day.Nodes)
		}
	})

	t.Run("double_swap_returns_to_identity_across_reconcile_methods", func(t *testing.T) {
		pA10 := model.ProxyProfile{ID: 10, Name: "Node-A", Protocol: model.ProtocolVLESS}
		pB11 := model.ProxyProfile{ID: 11, Name: "Node-B", Protocol: model.ProtocolTrojan}
		pB10 := model.ProxyProfile{ID: 10, Name: "Node-B", Protocol: model.ProtocolTrojan}
		pA11 := model.ProxyProfile{ID: 11, Name: "Node-A", Protocol: model.ProtocolVLESS}
		swap := map[int64]int64{10: 11, 11: 10}

		for _, mode := range []string{"synced", "subscription", "remap"} {
			t.Run(mode, func(t *testing.T) {
				ts := OpenTrafficStore(t.TempDir())
				ts.Record(now, []model.AppTrafficDelta{
					{App: "app.exe", ProfileID: 10, ProxyUp: 100, ProxyDown: 200},
					{App: "app.exe", ProfileID: 11, ProxyUp: 300, ProxyDown: 400},
				})

				applySwap := func(before, after []model.ProxyProfile) {
					switch mode {
					case "synced":
						ts.ReconcileSyncedNodes(before, after, swap, swap, nil, nil)
					case "subscription":
						ts.ReconcileSubscriptionNodes(before, after, swap, nil)
					case "remap":
						ts.RemapNodes(swap)
					}
				}
				applySwap([]model.ProxyProfile{pA10, pB11}, []model.ProxyProfile{pB10, pA11})
				applySwap([]model.ProxyProfile{pB10, pA11}, []model.ProxyProfile{pA10, pB11})

				ts.mu.Lock()
				redirectCount := len(ts.redirects)
				ts.mu.Unlock()
				if redirectCount != 0 {
					t.Fatalf("%s double swap left non-identity redirects: %+v", mode, ts.redirects)
				}

				// Late deltas after double swap must land on their original IDs (10 -> Node-A, 11 -> Node-B).
				ts.Record(now, []model.AppTrafficDelta{
					{App: "app.exe", ProfileID: 10, ProxyUp: 7, ProxyDown: 8},
					{App: "app.exe", ProfileID: 11, ProxyUp: 9, ProxyDown: 10},
				})
				day := ts.Query("day", now)
				if got := day.Nodes[10]; got.TxBytes != 107 || got.RxBytes != 208 {
					t.Fatalf("%s node 10 mismatch after double swap: %+v", mode, got)
				}
				if got := day.Nodes[11]; got.TxBytes != 309 || got.RxBytes != 410 {
					t.Fatalf("%s node 11 mismatch after double swap: %+v", mode, got)
				}
			})
		}
	})

	t.Run("archive_deleted_after_existing_redirect_preserves_first_tombstone", func(t *testing.T) {
		ts := OpenTrafficStore(t.TempDir())
		ts.Record(now, []model.AppTrafficDelta{
			{App: "app.exe", ProfileID: 10, ProxyUp: 50, ProxyDown: 60},
		})
		ts.ArchiveDeletedNodes([]model.ProxyProfile{{ID: 10, Name: "First-10", Protocol: model.ProtocolVLESS}}, map[int64]bool{10: true})

		// Suppose a synthetic row at positive 10 appears later (e.g. reused ID) and is archived again.
		ts.mu.Lock()
		firstTomb := ts.redirects[10]
		ts.data.DailyNodes[formatDayKey(now)][10] = model.NodeTrafficTotal{TxBytes: 1, RxBytes: 2, ProfileName: "Second-10", Protocol: "TROJAN"}
		ts.mu.Unlock()

		ts.ArchiveDeletedNodes([]model.ProxyProfile{{ID: 10, Name: "Second-10", Protocol: model.ProtocolTrojan}}, map[int64]bool{10: true})
		ts.mu.Lock()
		afterTomb := ts.redirects[10]
		ts.mu.Unlock()
		if afterTomb != firstTomb {
			t.Fatalf("second ArchiveDeletedNodes overwrote redirect 10 -> %d with %d", firstTomb, afterTomb)
		}
	})
}
