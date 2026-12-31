package outboundgroup

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/experimental/cachefile"
	"github.com/sagernet/sing-box/option"
	M "github.com/sagernet/sing/common/metadata"
)

func TestSmartSelectiveClearAcrossRestarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.db")
	tags := []string{"n_1", "n_2", "n_3"}
	open := func() (*Smart, func()) {
		scope := adapter.NewScope(t.Context(), nil)
		cache := cachefile.New(t.Context(), nil, option.CacheFileOptions{Enabled: true, Path: path})
		if err := cache.Start(adapter.StartStateInitialize, scope); err != nil {
			t.Fatal(err)
		}
		s := startSmartWithCache(t, cache, tags, nil)
		return s, func() { s.Close(); scope.Close() }
	}
	s, closeDB := open()
	old := time.Now().Add(-2 * time.Hour)
	s.RecordExternalDelay("n_2", 45, &adapter.URLTestHistory{Time: old, Delay: 45})
	s.RecordExternalDelay("n_3", 115, &adapter.URLTestHistory{Time: old, Delay: 115})
	closeDB()
	s, closeDB = open()
	if s.NowTag() != "n_2" {
		t.Error("missing warm start")
	}
	s.ClearDelays([]string{"n_2"})
	if s.nodes[1].seedDelay != 0 || s.NowTag() != "n_3" {
		t.Error("cleared hint still active")
	}
	state, _ := s.loadPersistedState(time.Now())
	if state.SavedAt != old.Unix() || len(state.Delays) != 1 || state.Delays["n_3"] != 115 {
		t.Errorf("after selective clear: %+v", state)
	}
	closeDB()
	s, closeDB = open()
	defer closeDB()
	if s.nodes[1].seedDelay != 0 || s.nodes[2].seedDelay != 115 {
		t.Error("wrong hints on restart")
	}
	s.ClearDelays(tags)
	if s.cache.LoadSelected(s.cacheKey()) != "" {
		t.Error("cache not empty after clear")
	}
}

func TestSmartCloseAfterOutage(t *testing.T) {
	cache := newStubSmartCacheFile()
	s := startSmartWithCache(t, cache, []string{"n_1", "n_2"}, nil)
	for _, n := range s.nodes {
		n.Outbound = smartProbeOutbound{tag: n.Tag(), dial: func(context.Context, string, M.Socksaddr) (net.Conn, error) { return nil, errors.New("offline") }}
		n.sample(&adapter.URLTestHistory{Time: time.Now().Add(-2 * time.Hour), Delay: 60})
	}
	s.persistState(true)
	s.probeWithMode(s.ctx, true)
	for _, n := range s.nodes {
		if !n.probeFailed || n.failures != 0 {
			t.Fatal("all failed probes should not enter cooldown")
		}
	}
	s.Close()
	if raw := cache.LoadSelected(s.cacheKey()); raw != "" {
		t.Errorf("failed samples persisted on close: %s", raw)
	}
}

type blockedSmartCache struct {
	*stubSmartCacheFile
	entered, release chan struct{}
}

func (c *blockedSmartCache) StoreSelected(key, value string) error {
	if value != "" {
		close(c.entered)
		<-c.release
	}
	return c.stubSmartCacheFile.StoreSelected(key, value)
}

func TestSmartResetDuringCacheWrite(t *testing.T) {
	cache := &blockedSmartCache{newStubSmartCacheFile(), make(chan struct{}), make(chan struct{})}
	s := startSmartWithCache(t, cache, []string{"n_1", "n_2"}, nil)
	s.RecordExternalDelay("n_2", 63, &adapter.URLTestHistory{Time: time.Now(), Delay: 63})
	written, reset := make(chan struct{}), make(chan struct{})
	go func() { s.persistState(false); close(written) }()
	select {
	case <-cache.entered:
	case <-time.After(time.Second):
		t.Fatal("write did not start")
	}
	go func() { s.ResetStats(); close(reset) }()
	select {
	case <-reset:
	case <-time.After(100 * time.Millisecond):
	}
	close(cache.release)
	<-written
	<-reset
	s.Close()
	if raw := cache.LoadSelected(s.cacheKey()); raw != "" {
		t.Errorf("late write undid reset: %s", raw)
	}
}

func TestSmartCacheMixedAgesAndPruning(t *testing.T) {
	cache := newStubSmartCacheFile()
	tags := []string{"n_1", "n_2", "n_3"}
	now := time.Now()
	stale := now.Add(-25 * time.Hour).Unix()
	old := now.Add(-3 * time.Hour).Unix()
	state := smartPersistedState{
		Primary: "n_1", Delays: map[string]int{"n_1": 10, "n_2": 90, "n_3": 200},
		SavedAt: now.Unix(), SampledAt: map[string]int64{"n_1": stale, "n_2": old, "n_3": now.Unix()},
	}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	_ = cache.StoreSelected(smartCacheKeyPrefix+"proxy", string(raw))
	s := startSmartWithCache(t, cache, tags, nil)
	if s.nodes[0].seedDelay != 0 || s.NowTag() != "n_2" {
		t.Error("newer peer revived expired primary")
	}
	if !s.RemoveCandidates([]string{"n_3"}) {
		t.Fatal("prune rejected")
	}
	got, _ := s.loadPersistedState(now)
	if len(got.Delays) != 1 || got.Delays["n_2"] != 90 || got.SavedAt != old {
		t.Errorf("after prune: %+v", got)
	}
	s.RecordExternalDelay("n_2", 0, nil)
	s.Close()
	if cache.LoadSelected(s.cacheKey()) != "" {
		t.Fatal("failed manual test persisted as a warm hint")
	}
}

func TestSmartLegacyCacheDoesNotRenewOnClose(t *testing.T) {
	cache := newStubSmartCacheFile()
	old := time.Now().Add(-3 * time.Hour).Unix()
	raw, err := json.Marshal(smartPersistedState{Primary: "n_2", Delays: map[string]int{"n_2": 48}, SavedAt: old})
	if err != nil {
		t.Fatal(err)
	}
	_ = cache.StoreSelected(smartCacheKeyPrefix+"proxy", string(raw))
	s := startSmartWithCache(t, cache, []string{"n_1", "n_2"}, map[string]int{"n_1": 200})
	if s.NowTag() != "n_2" {
		t.Error("lost legacy hint")
	}
	s.Close()
	got, _ := s.loadPersistedState(time.Now())
	if got.SavedAt != old || len(got.Delays) != 1 || got.Delays["n_2"] != 48 {
		t.Errorf("restored hints were refreshed: %+v", got)
	}
}

func TestSmartInterfaceUpdatedClearsProbeFailed(t *testing.T) {
	cache := newStubSmartCacheFile()
	s := startSmartWithCache(t, cache, []string{"n_1", "n_2"}, nil)
	now := time.Now()
	s.mu.Lock()
	s.nodes[0].sample(&adapter.URLTestHistory{Time: now, Delay: 40})
	s.nodes[1].sample(&adapter.URLTestHistory{Time: now, Delay: 120})
	s.nodes[0].probeFailed = true
	s.nodes[1].probeFailed = true
	s.nodes[0].penalize(now)
	s.mu.Unlock()

	s.InterfaceUpdated(s.ctx)

	s.mu.Lock()
	f0, f1 := s.nodes[0].probeFailed, s.nodes[1].probeFailed
	seed0, seed1 := s.nodes[0].seedDelay, s.nodes[1].seedDelay
	s.mu.Unlock()
	if f0 || f1 {
		t.Fatalf("InterfaceUpdated left stale probeFailed flags: n_1=%t n_2=%t", f0, f1)
	}
	if seed0 != 40 || seed1 != 120 {
		t.Fatalf("InterfaceUpdated lost demoted seed delays: n_1=%.0f n_2=%.0f", seed0, seed1)
	}
	// Closing before the new network probe finishes must retain valid demoted hints instead of wiping them.
	s.Close()
	got, has := s.loadPersistedState(time.Now())
	if !has || got.Delays["n_1"] != 40 || got.Delays["n_2"] != 120 {
		t.Fatalf("expected demoted hints preserved on close after network switch, got has=%t state=%+v", has, got)
	}
}

func TestSmartFutureCachedTimestampIgnored(t *testing.T) {
	cache := newStubSmartCacheFile()
	future := time.Now().Add(2 * time.Hour).Unix()
	raw, err := json.Marshal(smartPersistedState{
		Primary:   "n_1",
		Delays:    map[string]int{"n_1": 30},
		SavedAt:   future,
		SampledAt: map[string]int64{"n_1": future},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = cache.StoreSelected(smartCacheKeyPrefix+"proxy", string(raw))

	s := startSmartWithCache(t, cache, []string{"n_1", "n_2"}, nil)
	defer s.Close()
	s.mu.Lock()
	seed := s.nodes[0].seedDelay
	sampled := s.nodes[0].sampled
	s.mu.Unlock()
	if seed != 0 || !sampled.IsZero() {
		t.Fatalf("future cached timestamp must be ignored: seed=%.0f sampled=%v", seed, sampled)
	}
	// Live sample at current clock must NOT be dropped by a future sampled timestamp.
	s.RecordExternalDelay("n_1", 55, &adapter.URLTestHistory{Time: time.Now(), Delay: 55})
	s.mu.Lock()
	count := s.nodes[0].count
	s.mu.Unlock()
	if count != 1 {
		t.Fatalf("expected live sample accepted after ignoring future cache timestamp, got count=%d", count)
	}
}

func TestSmartCorruptAndPrimarylessCacheClearedOnReset(t *testing.T) {
	now := time.Now().Unix()
	cases := []struct {
		name string
		raw  string
	}{
		{name: "corrupt", raw: "{not-valid-json"},
		{name: "primaryless", raw: `{"d":{"n_1":50},"t":` + jsonInt(now) + `}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cache := newStubSmartCacheFile()
			_ = cache.StoreSelected(smartCacheKeyPrefix+"proxy", tc.raw)
			s := startSmartWithCache(t, cache, []string{"n_1", "n_2"}, nil)
			s.ResetStats()
			s.Close()
			if got := cache.LoadSelected(s.cacheKey()); got != "" {
				t.Fatalf("%s cache entry not cleared on ResetStats: %q", tc.name, got)
			}
		})
	}
}

func jsonInt(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
