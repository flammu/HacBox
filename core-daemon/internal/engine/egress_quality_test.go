package engine

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestEgressScoreRace(t *testing.T) {
	for _, slow := range []bool{false, true} {
		t.Run(fmt.Sprint("slow=", slow), func(t *testing.T) {
			var stage1Hits, stage2Hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/fast" {
					stage2Hits.Add(1)
					fmt.Fprint(w, `{"query":"192.0.2.1","status":"success","hosting":true}`)
					return
				}
				stage1Hits.Add(1)
				delay := 60 * time.Millisecond
				if slow {
					delay = 2 * time.Second
				}
				select {
				case <-r.Context().Done():
					return
				case <-time.After(delay):
				}
				fmt.Fprint(w, `{"ip":"192.0.2.2","risk":{"risk_score":8}}`)
			}))
			defer server.Close()
			scored := []egressEndpoint{{"ipquery.io", server.URL + "/score", parseIpQuery}}
			rich := []egressEndpoint{{"ip-api.com", server.URL + "/fast", parseIpApiCom}}
			start := time.Now()
			info, err := inspectEgressWithEndpoints(t.Context(), server.Client(), false, scored, rich, nil, 250*time.Millisecond)
			if err != nil || info == nil || stage1Hits.Load() != 1 {
				t.Fatalf("missing result or duplicate requests: err=%v stage1=%d", err, stage1Hits.Load())
			}
			if slow {
				if elapsed := time.Since(start); elapsed < 200*time.Millisecond || elapsed > time.Second || info.AbuserScore != nil || info.Source != "ip-api.com" || stage2Hits.Load() != 1 {
					t.Fatalf("unexpected fallback timing/result %v %+v stage2=%d", elapsed, info, stage2Hits.Load())
				}
			} else if info.AbuserScore == nil || *info.AbuserScore != 8 || info.Source != "ipquery.io" || info.IP != "192.0.2.2" || stage2Hits.Load() != 0 {
				t.Fatalf("stage 1 winner should not call stage 2: %+v stage2=%d", info, stage2Hits.Load())
			}
		})
	}
}

func TestEgressProviderScores(t *testing.T) {
	for _, score := range []int{0, 8, 100} {
		info := parseIpPure([]byte(fmt.Sprintf(`{"ip":"192.0.2.1","fraudScore":%d,"isDataCenter":true}`, score)), false, 1)
		if info == nil || info.AbuserScore == nil || *info.AbuserScore != float64(score) || info.IpType != "DATACENTER" {
			t.Fatal(info)
		}
	}
	if v := parseIpPure([]byte(`{"ip":"192.0.2.1","isResidential":true}`), true, 1); v.AbuserScore != nil || v.Quality != "CLEAN" {
		t.Fatal(v)
	}
	if v := parseIpApiIs([]byte(`{"ip":"192.0.2.1","company":{"abuser_score":"0.08 (High)"}}`), false, 1); v.AbuserScore == nil || *v.AbuserScore != 8 {
		t.Fatal(v)
	}
}

func TestEgressScoreFormatsAndGrades(t *testing.T) {
	for _, raw := range []string{"-0.08", "error 8", "101", "unrated"} {
		if abuserPoints(raw) != nil {
			t.Fatalf("invalid score %q", raw)
		}
	}
	for raw, want := range map[string]float64{"0": 0, "0.0012 (Very Low)": 0.12, "1%": 1, "0.08 (High)": 8} {
		if got := abuserPoints(raw); got == nil || math.Abs(*got-want) > 1e-9 {
			t.Fatalf("wrong score for %q", raw)
		}
	}
	for _, tc := range []struct{ risk, grade string }{
		{`{"risk_score":8}`, "CLEAN"}, {`{"risk_score":8, "is_datacenter":true}`, "GOOD"},
		{`{"risk_score":31}`, "MODERATE"}, {`{"risk_score":60}`, "RISKY"},
		{`{"is_tor":true}`, "RISKY"}, {`null`, "UNKNOWN"},
	} {
		v := parseIpQuery([]byte(`{"ip":"192.0.2.1","risk":`+tc.risk+`}`), false, 0)
		if v.Quality != tc.grade {
			t.Fatalf("risk %s: got %s, want %s", tc.risk, v.Quality, tc.grade)
		}
	}
}

func TestFraudQualityParity(t *testing.T) {
	pt := func(v float64) *float64 { return &v }
	cases := []struct {
		name   string
		ipType string
		score  *float64
		proxy  bool
		tor    bool
		want   string
	}{
		{name: "residential_clean", ipType: "RESIDENTIAL", score: pt(0), want: "CLEAN"},
		{name: "mobile_clean_boundary", ipType: "MOBILE", score: pt(10), want: "CLEAN"},
		{name: "education_clean_zero", ipType: "EDUCATION", score: pt(0), want: "CLEAN"},
		{name: "education_clean_nil", ipType: "EDUCATION", score: nil, want: "CLEAN"},
		{name: "education_good_above_10", ipType: "EDUCATION", score: pt(11), want: "GOOD"},
		{name: "business_clean_boundary", ipType: "BUSINESS", score: pt(10), want: "CLEAN"},
		{name: "business_clean_nil", ipType: "BUSINESS", score: nil, want: "CLEAN"},
		{name: "business_good_above_10", ipType: "BUSINESS", score: pt(30), want: "GOOD"},
		{name: "business_moderate_proxy", ipType: "BUSINESS", score: pt(0), proxy: true, want: "MODERATE"},
		{name: "education_moderate_score", ipType: "EDUCATION", score: pt(31), want: "MODERATE"},
		{name: "education_risky_tor", ipType: "EDUCATION", score: pt(0), tor: true, want: "RISKY"},
		{name: "business_risky_score", ipType: "BUSINESS", score: pt(60), want: "RISKY"},
		{name: "datacenter_capped_at_good", ipType: "DATACENTER", score: pt(0), want: "GOOD"},
		{name: "unknown_unscored", ipType: "UNKNOWN", score: nil, want: "UNKNOWN"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := fraudQuality(tc.ipType, tc.score, tc.proxy, tc.tor); got != tc.want {
				t.Fatalf("fraudQuality(%q, %v, proxy=%v, tor=%v) = %q, want %q", tc.ipType, tc.score, tc.proxy, tc.tor, got, tc.want)
			}
		})
	}
}

func TestIpApiIsDoesNotPreemptFraudScore(t *testing.T) {
	var stage2Hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ippure" {
			time.Sleep(60 * time.Millisecond)
			fmt.Fprint(w, `{"ip":"192.0.2.3","fraudScore":12,"isResidential":true}`)
		} else {
			stage2Hits.Add(1)
			fmt.Fprint(w, `{"ip":"192.0.2.1","company":{"abuser_score":"0.08 (High)"}}`)
		}
	}))
	defer server.Close()
	got, err := inspectEgressWithEndpoints(
		t.Context(),
		server.Client(),
		false,
		[]egressEndpoint{{"my.ippure.com", server.URL + "/ippure", parseIpPure}},
		[]egressEndpoint{{"ipapi.is", server.URL + "/ipapi", parseIpApiIs}},
		nil,
		300*time.Millisecond,
	)
	if err != nil || got == nil || got.Source != "my.ippure.com" || got.AbuserScore == nil || *got.AbuserScore != 12 || stage2Hits.Load() != 0 {
		t.Fatalf("ipapi.is preempted real fraud score: err=%v got=%+v stage2=%d", err, got, stage2Hits.Load())
	}
}

func TestEgressStage1IPv6UnscoredWaitsForScoredPeer(t *testing.T) {
	var stage2Hits, stage3Hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ippure":
			// IPv6 response with fraudScore & isResidential omitted -> AbuserScore=nil, Quality=UNKNOWN
			fmt.Fprint(w, `{"ip":"2001:db8::1","countryCode":"US"}`)
		case "/ipquery":
			time.Sleep(80 * time.Millisecond)
			fmt.Fprint(w, `{"ip":"192.0.2.9","risk":{"risk_score":5}}`)
		case "/rich":
			stage2Hits.Add(1)
			fmt.Fprint(w, `{"query":"192.0.2.1","status":"success"}`)
		case "/basic":
			stage3Hits.Add(1)
			fmt.Fprint(w, `{"ip":"192.0.2.2"}`)
		}
	}))
	defer server.Close()

	got, err := inspectEgressWithEndpoints(
		t.Context(),
		server.Client(),
		false,
		[]egressEndpoint{
			{"my.ippure.com", server.URL + "/ippure", parseIpPure},
			{"ipquery.io", server.URL + "/ipquery", parseIpQuery},
		},
		[]egressEndpoint{{"ip-api.com", server.URL + "/rich", parseIpApiCom}},
		[]egressEndpoint{{"ip.sb", server.URL + "/basic", parseIpSb}},
		400*time.Millisecond,
	)
	if err != nil || got == nil || got.Source != "ipquery.io" || got.AbuserScore == nil || *got.AbuserScore != 5 {
		t.Fatalf("expected ipquery.io to win Stage 1 over unscored IPv6 my.ippure.com: err=%v got=%+v", err, got)
	}
	if stage2Hits.Load() != 0 || stage3Hits.Load() != 0 {
		t.Fatalf("unexpected fallback hits: stage2=%d stage3=%d", stage2Hits.Load(), stage3Hits.Load())
	}
}

func TestEgressStage1IPv6UnscoredFallsBackToRichThenBackup(t *testing.T) {
	t.Run("stage2_rich_wins_when_peer_fails", func(t *testing.T) {
		var stage3Hits atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/ippure":
				fmt.Fprint(w, `{"ip":"2001:db8::1","countryCode":"US"}`)
			case "/ipquery":
				w.WriteHeader(http.StatusBadGateway)
			case "/rich":
				fmt.Fprint(w, `{"query":"192.0.2.4","status":"success","hosting":false}`)
			case "/basic":
				stage3Hits.Add(1)
				fmt.Fprint(w, `{"ip":"192.0.2.5"}`)
			}
		}))
		defer server.Close()

		got, err := inspectEgressWithEndpoints(
			t.Context(),
			server.Client(),
			false,
			[]egressEndpoint{
				{"my.ippure.com", server.URL + "/ippure", parseIpPure},
				{"ipquery.io", server.URL + "/ipquery", parseIpQuery},
			},
			[]egressEndpoint{{"ip-api.com", server.URL + "/rich", parseIpApiCom}},
			[]egressEndpoint{{"ip.sb", server.URL + "/basic", parseIpSb}},
			300*time.Millisecond,
		)
		if err != nil || got == nil || got.Source != "ip-api.com" || got.Quality != "CLEAN" || stage3Hits.Load() != 0 {
			t.Fatalf("expected Stage 2 rich provider to win: err=%v got=%+v stage3=%d", err, got, stage3Hits.Load())
		}
	})

	t.Run("stage1_backup_returned_without_stage3_when_stage2_fails", func(t *testing.T) {
		var stage3Hits atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/ippure":
				fmt.Fprint(w, `{"ip":"2001:db8::1","countryCode":"US"}`)
			case "/ipquery", "/rich":
				w.WriteHeader(http.StatusBadGateway)
			case "/basic":
				stage3Hits.Add(1)
				fmt.Fprint(w, `{"ip":"192.0.2.5"}`)
			}
		}))
		defer server.Close()

		got, err := inspectEgressWithEndpoints(
			t.Context(),
			server.Client(),
			false,
			[]egressEndpoint{
				{"my.ippure.com", server.URL + "/ippure", parseIpPure},
				{"ipquery.io", server.URL + "/ipquery", parseIpQuery},
			},
			[]egressEndpoint{{"ip-api.com", server.URL + "/rich", parseIpApiCom}},
			[]egressEndpoint{{"ip.sb", server.URL + "/basic", parseIpSb}},
			300*time.Millisecond,
		)
		if err != nil || got == nil || got.Source != "my.ippure.com" || got.IP != "2001:db8::1" || stage3Hits.Load() != 0 {
			t.Fatalf("expected held Stage 1 IPv6 backup without hitting Stage 3: err=%v got=%+v stage3=%d", err, got, stage3Hits.Load())
		}
	})

	t.Run("stage1_unscored_rich_quality_skips_stage2", func(t *testing.T) {
		var stage2Hits atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/ippure":
				fmt.Fprint(w, `{"ip":"192.0.2.7","isResidential":true}`)
			case "/ipquery":
				w.WriteHeader(http.StatusBadGateway)
			case "/rich":
				stage2Hits.Add(1)
				fmt.Fprint(w, `{"query":"192.0.2.8","status":"success"}`)
			}
		}))
		defer server.Close()

		got, err := inspectEgressWithEndpoints(
			t.Context(),
			server.Client(),
			false,
			[]egressEndpoint{
				{"my.ippure.com", server.URL + "/ippure", parseIpPure},
				{"ipquery.io", server.URL + "/ipquery", parseIpQuery},
			},
			[]egressEndpoint{{"ip-api.com", server.URL + "/rich", parseIpApiCom}},
			nil,
			300*time.Millisecond,
		)
		if err != nil || got == nil || got.Source != "my.ippure.com" || got.Quality != "CLEAN" || stage2Hits.Load() != 0 {
			t.Fatalf("expected Stage 1 non-UNKNOWN backup to return without Stage 2: err=%v got=%+v stage2=%d", err, got, stage2Hits.Load())
		}
	})
}
