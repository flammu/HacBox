package store

import (
	"testing"
	"time"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
)

func TestFirstDeltaAfterProfileRemoval(t *testing.T) {
	for _, m := range []string{"archive", "refresh", "cloud-ID-reuse"} {
		t.Run(m, func(t *testing.T) {
			dir := t.TempDir()
			s := OpenTrafficStore(dir)
			now := time.Now()
			old := model.ProxyProfile{ID: 10, Name: "A", Protocol: model.ProtocolTrojan}
			replacement := model.ProxyProfile{ID: 10, Name: "B", Protocol: model.ProtocolSOCKS5}
			before := []model.ProxyProfile{old}
			deleted := map[int64]bool{10: true}
			switch m {
			case "archive":
				s.ArchiveDeletedNodes(before, deleted)
			case "refresh":
				s.ReconcileSubscriptionNodes(before, nil, nil, deleted)
			case "cloud-ID-reuse":
				s.ReconcileSyncedNodes(before, []model.ProxyProfile{replacement}, map[int64]int64{}, nil, nil, nil)
				s.SetProfileLookup(func(id int64) (NodeMeta, bool) { return NodeMetaFromProfile(replacement), true })
			}
			if len(s.Query("day", now).Nodes) != 0 {
				t.Fatal("created phantom row")
			}
			s.Record(now, []model.AppTrafficDelta{{App: "fake", ProfileID: 10, ProxyUp: 123, ProxyDown: 456}})
			if e := s.Flush(); e != nil {
				t.Fatal(e)
			}
			v := OpenTrafficStore(dir).Query("day", now).Nodes
			for id, r := range v {
				if id >= 0 || r.ProfileName != "A" || r.TxBytes != 123 || r.RxBytes != 456 {
					t.Errorf("first final delta after removal: id=%d name=%q up=%d down=%d", id, r.ProfileName, r.TxBytes, r.RxBytes)
				}
			}
			if len(v) != 1 {
				t.Fatal("wrong row count", len(v))
			}
		})
	}
}
