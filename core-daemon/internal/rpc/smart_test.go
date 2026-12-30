package rpc

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
)

func TestSmartSelectionKeepsRealProfiles(t *testing.T) {
	s, _, first, second := newPolicySelectionServer(t, "")
	call := func(method string, p map[string]any) error {
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.dispatch(method, data)
		return err
	}
	selectSmart := func() error { return call("smart/select", map[string]any{"groupId": first.GroupID}) }
	if selectSmart() == nil {
		t.Fatal("accepted disabled Smart in policy mode")
	}
	if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.PolicyGroupsEnabled = false
		st.SmartMode.Enabled = true
		st.SmartMode.IncludeRegex = "missing"
	}); err != nil {
		t.Fatal(err)
	}
	if selectSmart() == nil || s.store.Settings().SmartMode.Active {
		t.Fatal("empty pool committed")
	}
	if _, err := s.store.UpdateSettings(func(st *model.AppSettings) { st.SmartMode.IncludeRegex = "" }); err != nil {
		t.Fatal(err)
	}
	if err := selectSmart(); err != nil {
		t.Fatal(err)
	}
	st := s.store.Settings()
	if !st.SmartMode.Active || st.SmartMode.ActiveGroupID != first.GroupID || st.SelectedProfileId != first.ID || len(s.store.Profiles()) != 2 {
		t.Fatal("virtual node changed selection or count")
	}
	if err := call("profile/select", map[string]any{"profileId": second.ID}); err != nil {
		t.Fatal(err)
	}
	if st := s.store.Settings(); st.SmartMode.Active || st.SelectedProfileId != second.ID {
		t.Fatal("real selection did not exit Smart")
	}
	if err := selectSmart(); err != nil {
		t.Fatal(err)
	}
	st = s.store.Settings()
	st.SmartMode.Enabled = false
	if err := call("settings/update", map[string]any{"settings": st, "fields": []string{"smartMode"}}); err != nil {
		t.Fatal(err)
	}
	if st := s.store.Settings(); st.SmartMode.Active || st.SmartMode.Enabled || st.SelectedProfileId != second.ID {
		t.Fatal("disable lost real fallback")
	}
}

func TestSmartLivePoolMutation(t *testing.T) {
	// The fixture uses a fresh data directory and loopback listener. OS proxy,
	// transparent proxy and TUN are disabled throughout the test.
	s, _, first, second := newPolicySelectionServer(t, "")
	if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.PolicyGroupsEnabled = false
		st.SmartMode.Enabled = true
		st.UrlTestUrl = "http://127.0.0.1:1/"
	}); err != nil {
		t.Fatal(err)
	}
	selectParams, _ := json.Marshal(map[string]int64{"groupId": first.GroupID})
	if _, err := s.dispatch("smart/select", selectParams); err != nil {
		t.Fatal(err)
	}
	if err := s.startCore(); err != nil {
		t.Fatal(err)
	}
	defer s.stopCore()
	check := func(size int) {
		t.Helper()
		groups := s.engine.OutboundGroups()
		if !s.engine.SmartRunning() || len(groups) != 1 || len(groups[0].All) != size || s.store.Settings().SelectedProfileId != first.ID {
			t.Fatalf("want %d candidates with original fallback, got %+v", size, groups)
		}
	}
	check(2)
	del, _ := json.Marshal(map[string]int64{"profileId": second.ID})
	if _, err := s.dispatch("profile/delete", del); err != nil {
		t.Fatal(err)
	}
	check(1)
	second.ID = 0
	data, _ := json.Marshal(second)
	if _, err := s.dispatch("profile/save", data); err != nil {
		t.Fatal(err)
	}
	check(2)
	st := s.store.Settings()
	st.SmartMode.IncludeRegex = "no-matches"
	data, _ = json.Marshal(map[string]any{"settings": st, "fields": []string{"smartMode"}})
	if _, err := s.dispatch("settings/update", data); err == nil || s.store.Settings().SmartMode.IncludeRegex != "" {
		t.Fatal("invalid live filter committed")
	}
	check(2)
	st.SmartMode.IncludeRegex = ""
	st.SmartMode.Enabled = false
	data, _ = json.Marshal(map[string]any{"settings": st, "fields": []string{"smartMode"}})
	if _, err := s.dispatch("settings/update", data); err != nil {
		t.Fatal(err)
	}
	if s.engine.SmartRunning() || !s.engine.IsRunning() || s.store.Settings().SelectedProfileId != first.ID {
		t.Fatal("disable did not return to the real node")
	}
}

func TestSmartOtherSubscriptionImportAndRefresh(t *testing.T) {
	s, _, first, _ := newPolicySelectionServer(t, "")
	if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.PolicyGroupsEnabled = false
		st.SmartMode.Enabled = true
	}); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]int64{"groupId": first.GroupID})
	if _, err := s.dispatch("smart/select", raw); err != nil {
		t.Fatal(err)
	}
	var port atomic.Int32
	port.Store(1234)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "proxies:\n  - name: other\n    type: socks5\n    server: 127.0.0.1\n    port: %d\n", port.Load())
	}))
	defer site.Close()
	for _, mode := range []string{"NODES_ONLY", "FULL_CONFIG"} {
		sub, err := s.importSubscriptionURLWithOptions(site.URL+"/"+mode, "test-"+mode, mode, "", true, 1)
		if err != nil {
			t.Fatal(err)
		}
		group := sub.(map[string]any)["group"].(model.ProxyGroup)
		port.Add(1)
		if _, err = s.refreshSubscriptionGroup(group); err != nil {
			t.Fatal(err)
		}
		actual := s.groupProfiles(group.ID)
		if len(actual) != 1 || actual[0].Config.ServerPort != int(port.Load()) {
			t.Fatal("other group not refreshed")
		}
		st := s.store.Settings()
		if st.SelectedGroupId != first.GroupID || st.SelectedProfileId != first.ID || st.SmartMode.ForGroup(first.GroupID, st.PolicyGroupsEnabled) == nil {
			t.Fatal("import changed active Smart group")
		}
	}
}

func TestSmartRemoveLastEligible(t *testing.T) {
	for _, name := range []string{"剩余流量: 100GB", "not-in-filter"} {
		s, _, first, second := newPolicySelectionServer(t, "")
		second.Name = name
		if _, err := s.store.SaveProfile(second); err != nil {
			t.Fatal(err)
		}
		if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
			st.PolicyGroupsEnabled = false
			st.SmartMode.Enabled = true
			st.SmartMode.ExcludeInfoNodes = true
			st.UrlTestUrl = "http://127.0.0.1:1/"
			if name == "not-in-filter" {
				st.SmartMode.IncludeRegex = "^US"
			}
		}); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(map[string]int64{"groupId": first.GroupID})
		if _, err := s.dispatch("smart/select", raw); err != nil {
			t.Fatal(err)
		}
		if err := s.startCore(); err != nil {
			t.Fatal(err)
		}
		raw, _ = json.Marshal(map[string]int64{"profileId": first.ID})
		if _, err := s.dispatch("profile/delete", raw); err != nil {
			t.Fatal(err)
		}
		st := s.store.Settings()
		if st.SmartMode.Active || st.SmartMode.ActiveGroupID != 0 || s.engine.SmartRunning() || len(s.store.Profiles()) != 1 || st.OutboundMode != "RULE" {
			t.Fatal("stale Smart or switched to DIRECT")
		}
		if err := s.stopCore(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSmartRefreshKeepsLastWorkingPool(t *testing.T) {
	s, _, _, _ := newPolicySelectionServer(t, "")
	if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.PolicyGroupsEnabled = false
		st.SmartMode.Enabled = true
		st.SmartMode.IncludeRegex = "^US"
	}); err != nil {
		t.Fatal(err)
	}
	var filtered atomic.Bool
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := "US"
		if filtered.Load() {
			name = "excluded"
		}
		fmt.Fprintf(w, "proxies:\n  - name: %s\n    type: socks5\n    server: 127.0.0.1\n    port: 1234\n", name)
	}))
	defer site.Close()
	sub, err := s.importSubscriptionURLWithOptions(site.URL+"/active", "active", "NODES_ONLY", "", true, 1)
	if err != nil {
		t.Fatal(err)
	}
	group := sub.(map[string]any)["group"].(model.ProxyGroup)
	raw, _ := json.Marshal(map[string]int64{"groupId": group.ID})
	if _, err := s.dispatch("smart/select", raw); err != nil {
		t.Fatal(err)
	}
	oldID := s.store.Settings().SelectedProfileId
	filtered.Store(true)
	if _, err := s.refreshSubscriptionGroup(group); err == nil {
		t.Fatal("refresh silently deselected Smart")
	}
	st := s.store.Settings()
	actual := s.groupProfiles(group.ID)
	if !st.SmartMode.Active || st.SelectedProfileId != oldID || len(actual) != 1 || actual[0].ID != oldID || actual[0].Name != "US" {
		t.Fatal("lost the previous Smart pool")
	}
}

func TestSmartBulkMutationsReloadWhenExitingSmart(t *testing.T) {
	for _, method := range []string{"profiles/deleteTimedOut", "profiles/deduplicate"} {
		t.Run(method, func(t *testing.T) {
			s, _, first, second := newPolicySelectionServer(t, "")
			first.Name = "US-1"
			first.LatencyMs = 15
			second.Name = "US-2"
			if method == "profiles/deleteTimedOut" {
				second.LatencyMs = 0
			} else {
				second.Config = first.Config
				second.LatencyMs = 80
			}
			if _, err := s.store.SaveProfile(first); err != nil {
				t.Fatal(err)
			}
			if _, err := s.store.SaveProfile(second); err != nil {
				t.Fatal(err)
			}
			if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
				st.PolicyGroupsEnabled = false
				st.SmartMode.Enabled = true
				st.SmartMode.IncludeRegex = "^US"
				st.SelectedProfileId = first.ID
				st.UrlTestUrl = "http://127.0.0.1:1/"
			}); err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(map[string]int64{"groupId": first.GroupID})
			if _, err := s.dispatch("smart/select", raw); err != nil {
				t.Fatal(err)
			}
			if err := s.startCore(); err != nil {
				t.Fatal(err)
			}
			defer s.stopCore()
			if !s.engine.SmartRunning() {
				t.Fatal("expected Smart to be running")
			}

			// Rename the fallback-selected profile out of the Smart filter while second remains
			// eligible, so SelectedProfileId stays on first.ID across the subsequent mutation.
			first.Name = "other"
			saveRaw, _ := json.Marshal(first)
			if _, err := s.dispatch("profile/save", saveRaw); err != nil {
				t.Fatal(err)
			}
			if st := s.store.Settings(); !st.SmartMode.Active || st.SelectedProfileId != first.ID || !s.engine.SmartRunning() {
				t.Fatalf("expected Smart still active on second with SelectedProfileId=%d, got %+v", first.ID, st.SmartMode)
			}

			if _, err := s.dispatch(method, raw); err != nil {
				t.Fatal(err)
			}
			st := s.store.Settings()
			if st.SmartMode.Active || st.SmartMode.ActiveGroupID != 0 {
				t.Fatalf("%s did not exit Smart in store: %+v", method, st.SmartMode)
			}
			if st.SelectedProfileId != first.ID {
				t.Fatalf("expected SelectedProfileId unchanged (%d), got %d", first.ID, st.SelectedProfileId)
			}
			if s.engine.SmartRunning() || !s.engine.IsRunning() {
				t.Fatalf("%s exited Smart in store but failed to reload running core (smartRunning=%v running=%v)", method, s.engine.SmartRunning(), s.engine.IsRunning())
			}
		})
	}
}
