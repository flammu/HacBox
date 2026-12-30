package rpc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSyncTestDoesNotCommitDraft(t *testing.T) {
	s := newIsolatedRPCServer(t)
	before := s.store.Settings()
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "demo" || p != "fixture" {
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(207)
	}))
	defer endpoint.Close()
	for _, pass := range []string{"fixture", "wrong"} {
		raw, _ := json.Marshal(map[string]any{"draft": map[string]string{"url": endpoint.URL, "username": "demo", "password": pass}})
		_, err := s.dispatch("sync/test", raw)
		if (err == nil) != (pass == "fixture") {
			t.Fatal("unexpected draft result", err)
		}
		after := s.store.Settings()
		if after.WebdavUrl != before.WebdavUrl || after.WebdavUsername != before.WebdavUsername || after.WebdavPassword != before.WebdavPassword || after.SyncProvider != before.SyncProvider {
			t.Fatal("draft was saved")
		}
	}
}
