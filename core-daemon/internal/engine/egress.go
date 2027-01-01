package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

type egressEndpoint struct {
	id     string
	url    string
	parser func(body []byte, isDirect bool, ts int64) *model.EgressIpInfo
}

const (
	defaultStage1Timeout        = 2400 * time.Millisecond
	defaultFallbackStageTimeout = 2500 * time.Millisecond
)

var (
	leadingAsnRe  = regexp.MustCompile(`(?i)^AS\d+\s+`)
	scoreNumberRe = regexp.MustCompile(`^(\d+(?:\.\d+)?)(%?)(?:\s|$)`)

	scoredEgressEndpoints = []egressEndpoint{
		{id: "ipquery.io", url: "https://api.ipquery.io/?format=json", parser: parseIpQuery},
		{id: "my.ippure.com", url: "https://my.ippure.com/v1/info", parser: parseIpPure},
	}
	fallbackRichEgressEndpoints = []egressEndpoint{
		{id: "ip-api.com", url: "http://ip-api.com/json/?fields=status,countryCode,country,city,isp,org,as,asname,mobile,proxy,hosting,query", parser: parseIpApiCom},
		{id: "iplocate.io", url: "https://iplocate.io/api/lookup", parser: parseIpLocate},
		{id: "ipapi.is", url: "https://api.ipapi.is/", parser: parseIpApiIs},
	}
	fallbackBasicEgressEndpoints = []egressEndpoint{
		{id: "ipwho.is", url: "https://ipwho.is/", parser: parseIpWhoIs},
		{id: "ip.sb", url: "https://api.ip.sb/geoip", parser: parseIpSb},
		{id: "ipinfo.io", url: "https://ipinfo.io/json", parser: parseIpInfo},
	}
)

func InspectEgressIP(ctx context.Context, proxyPort int, proxyDialer N.Dialer) (*model.EgressIpInfo, error) {
	isDirect := proxyDialer == nil && proxyPort <= 0
	tr := &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
		ForceAttemptHTTP2: false,
	}
	if proxyDialer != nil {
		tr.DialContext = func(dialCtx context.Context, network, addr string) (net.Conn, error) {
			return proxyDialer.DialContext(dialCtx, network, M.ParseSocksaddr(addr))
		}
	} else if proxyPort > 0 {
		if pu, err := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", proxyPort)); err == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   6 * time.Second,
	}
	defer tr.CloseIdleConnections()

	return inspectEgressWithEndpoints(
		ctx,
		client,
		isDirect,
		scoredEgressEndpoints,
		fallbackRichEgressEndpoints,
		fallbackBasicEgressEndpoints,
		defaultStage1Timeout,
	)
}

func inspectEgressWithEndpoints(
	ctx context.Context,
	client *http.Client,
	isDirect bool,
	scored, rich, basic []egressEndpoint,
	stage1Timeout time.Duration,
) (*model.EgressIpInfo, error) {
	if stage1Timeout <= 0 {
		stage1Timeout = defaultStage1Timeout
	}
	winner, backup := raceScoredEgressEndpoints(ctx, client, scored, isDirect, stage1Timeout)
	if winner != nil {
		return winner, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if backup != nil && backup.Quality != "" && backup.Quality != "UNKNOWN" {
		return backup, nil
	}
	if info := raceEgressEndpoints(ctx, client, rich, isDirect, defaultFallbackStageTimeout); info != nil {
		return info, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if backup != nil {
		return backup, nil
	}
	if info := raceEgressEndpoints(ctx, client, basic, isDirect, defaultFallbackStageTimeout); info != nil {
		return info, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("failed to inspect egress IP from all providers")
}

func fetchEgressEndpoint(ctx context.Context, client *http.Client, ep egressEndpoint, isDirect bool) *model.EgressIpInfo {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep.url, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "HacBox/0.2.4")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	_ = resp.Body.Close()
	if readErr != nil || resp.StatusCode != 200 {
		return nil
	}
	info := ep.parser(raw, isDirect, time.Now().UnixMilli())
	if info != nil && info.IP != "" {
		info.Source = ep.id
		return info
	}
	return nil
}

func raceScoredEgressEndpoints(
	ctx context.Context,
	client *http.Client,
	endpoints []egressEndpoint,
	isDirect bool,
	timeout time.Duration,
) (winner, backup *model.EgressIpInfo) {
	if len(endpoints) == 0 {
		return nil, nil
	}
	raceCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ch := make(chan *model.EgressIpInfo, len(endpoints))
	for _, ep := range endpoints {
		go func(e egressEndpoint) {
			ch <- fetchEgressEndpoint(raceCtx, client, e, isDirect)
		}(ep)
	}

	for range endpoints {
		select {
		case v := <-ch:
			if v == nil || v.IP == "" {
				continue
			}
			if v.Source != "ipapi.is" && v.AbuserScore != nil && v.Quality != "" && v.Quality != "UNKNOWN" {
				return v, nil
			}
			if backup == nil || ((backup.Quality == "" || backup.Quality == "UNKNOWN") && v.Quality != "" && v.Quality != "UNKNOWN") {
				backup = v
			}
		case <-raceCtx.Done():
			return nil, backup
		}
	}
	return nil, backup
}

func raceEgressEndpoints(
	ctx context.Context,
	client *http.Client,
	endpoints []egressEndpoint,
	isDirect bool,
	timeout time.Duration,
) *model.EgressIpInfo {
	if len(endpoints) == 0 {
		return nil
	}
	if timeout <= 0 {
		timeout = defaultFallbackStageTimeout
	}
	raceCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ch := make(chan *model.EgressIpInfo, len(endpoints))
	for _, ep := range endpoints {
		go func(e egressEndpoint) {
			ch <- fetchEgressEndpoint(raceCtx, client, e, isDirect)
		}(ep)
	}

	for range endpoints {
		select {
		case v := <-ch:
			if v != nil && v.IP != "" {
				return v
			}
		case <-raceCtx.Done():
			return nil
		}
	}
	return nil
}

func parseIpPure(raw []byte, isDirect bool, ts int64) *model.EgressIpInfo {
	var v struct {
		IP, CountryCode, Country, City, AsOrganization string
		ASN                                            int
		IsResidential                                  *bool
		IsDataCenter                                   bool
		FraudScore                                     any
	}
	if json.Unmarshal(raw, &v) != nil || v.IP == "" {
		return nil
	}
	info := &model.EgressIpInfo{
		IP: v.IP, CountryCode: strings.ToUpper(v.CountryCode), Country: v.Country,
		City: v.City, Org: cleanOrgName(v.AsOrganization), IpType: "UNKNOWN",
		IsDirect: isDirect, CheckedAtMs: ts,
	}
	if v.ASN > 0 {
		info.ASN = fmt.Sprintf("AS%d", v.ASN)
	}
	if v.IsResidential != nil && *v.IsResidential {
		info.IpType = "RESIDENTIAL"
	} else if v.IsDataCenter || v.IsResidential != nil {
		info.IpType = "DATACENTER"
	}
	if score, err := strconv.ParseFloat(fmtStr(v.FraudScore), 64); err == nil && score >= 0 && score <= 100 {
		info.AbuserScore = &score
	}
	info.Quality = fraudQuality(info.IpType, info.AbuserScore, false, false)
	return info
}

// ipquery.io and IPPure use fraud points (0–100). Keep these thresholds
// aligned with EgressIpInspector.evaluateFraudScoreQuality on Android.
func fraudQuality(ipType string, score *float64, proxy, tor bool) string {
	switch {
	case tor || score != nil && *score >= 60:
		return "RISKY"
	case proxy || score != nil && *score > 30:
		return "MODERATE"
	case (ipType == "RESIDENTIAL" || ipType == "MOBILE" || ipType == "EDUCATION" || ipType == "BUSINESS") && (score == nil || *score <= 10):
		return "CLEAN"
	case score == nil && ipType == "UNKNOWN":
		return "UNKNOWN"
	default:
		return "GOOD"
	}
}

func parseIpApiCom(raw []byte, isDirect bool, ts int64) *model.EgressIpInfo {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || fmtStr(m["status"]) != "success" {
		return nil
	}
	ip := fmtStr(m["query"])
	if ip == "" {
		return nil
	}
	hosting := fmtBool(m["hosting"])
	mobile := fmtBool(m["mobile"])
	proxy := fmtBool(m["proxy"])
	org := cleanOrgName(firstStr(fmtStr(m["org"]), fmtStr(m["asname"]), fmtStr(m["isp"])))
	asn := extractASN(fmtStr(m["as"]))
	ipType := "RESIDENTIAL"
	orgLower := strings.ToLower(org + " " + fmtStr(m["isp"]))
	if mobile {
		ipType = "MOBILE"
	} else if hosting {
		ipType = "DATACENTER"
	} else if strings.Contains(orgLower, "university") || strings.Contains(orgLower, "college") || strings.Contains(orgLower, "cernet") || strings.Contains(orgLower, "education") || strings.Contains(orgLower, "academic") {
		ipType = "EDUCATION"
	}
	quality := "CLEAN"
	if proxy {
		quality = "MODERATE"
	} else if hosting {
		quality = "GOOD"
	}
	return &model.EgressIpInfo{
		IP:           ip,
		CountryCode:  strings.ToUpper(fmtStr(m["countryCode"])),
		Country:      fmtStr(m["country"]),
		City:         fmtStr(m["city"]),
		Org:          org,
		ASN:          asn,
		IpType:       ipType,
		Quality:      quality,
		IsProxyOrVpn: proxy,
		IsDirect:     isDirect,
		CheckedAtMs:  ts,
	}
}

func parseIpQuery(raw []byte, isDirect bool, ts int64) *model.EgressIpInfo {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	ip := fmtStr(m["ip"])
	if ip == "" {
		return nil
	}
	isp, _ := m["isp"].(map[string]any)
	loc, _ := m["location"].(map[string]any)
	risk, _ := m["risk"].(map[string]any)
	isMobile := fmtBool(risk["is_mobile"])
	isDC := fmtBool(risk["is_datacenter"])
	isProxy := fmtBool(risk["is_proxy"]) || fmtBool(risk["is_vpn"]) || fmtBool(risk["is_tor"])
	ipType := "RESIDENTIAL"
	if isMobile {
		ipType = "MOBILE"
	} else if isDC {
		ipType = "DATACENTER"
	}
	if risk == nil {
		ipType = "UNKNOWN"
	}
	var scorePtr *float64
	if f, err := strconv.ParseFloat(fmtStr(risk["risk_score"]), 64); err == nil && f >= 0 && f <= 100 {
		scorePtr = &f
	}
	quality := fraudQuality(ipType, scorePtr, isProxy, fmtBool(risk["is_tor"]))
	return &model.EgressIpInfo{
		IP:           ip,
		CountryCode:  strings.ToUpper(fmtStr(loc["country_code"])),
		Country:      fmtStr(loc["country"]),
		City:         fmtStr(loc["city"]),
		Org:          cleanOrgName(firstStr(fmtStr(isp["org"]), fmtStr(isp["isp"]))),
		ASN:          extractASN(fmtStr(isp["asn"])),
		IpType:       ipType,
		Quality:      quality,
		AbuserScore:  scorePtr,
		IsProxyOrVpn: isProxy,
		IsDirect:     isDirect,
		CheckedAtMs:  ts,
	}
}

func parseIpLocate(raw []byte, isDirect bool, ts int64) *model.EgressIpInfo {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	ip := fmtStr(m["ip"])
	if ip == "" {
		return nil
	}
	asnObj, _ := m["asn"].(map[string]any)
	compObj, _ := m["company"].(map[string]any)
	privObj, _ := m["privacy"].(map[string]any)
	ipType := mapIpType(firstStr(fmtStr(compObj["type"]), fmtStr(asnObj["type"])))
	isProxy := fmtBool(privObj["is_vpn"]) || fmtBool(privObj["is_proxy"]) || fmtBool(privObj["is_tor"])
	quality := "CLEAN"
	if fmtBool(privObj["is_abuser"]) {
		quality = "RISKY"
	} else if isProxy {
		quality = "MODERATE"
	} else if ipType == "DATACENTER" {
		quality = "GOOD"
	}
	return &model.EgressIpInfo{
		IP:           ip,
		CountryCode:  strings.ToUpper(fmtStr(m["country_code"])),
		Country:      fmtStr(m["country"]),
		City:         fmtStr(m["city"]),
		Org:          cleanOrgName(firstStr(fmtStr(compObj["name"]), fmtStr(asnObj["name"]), fmtStr(m["org"]))),
		ASN:          extractASN(fmtStr(asnObj["asn"])),
		IpType:       ipType,
		Quality:      quality,
		IsProxyOrVpn: isProxy,
		IsDirect:     isDirect,
		CheckedAtMs:  ts,
	}
}

// ipapi.is usually supplies a fraction followed by a label, e.g. 0.0012 (Very Low).
func abuserPoints(raw string) *float64 {
	match := scoreNumberRe.FindStringSubmatch(raw)
	if match == nil {
		return nil
	}
	f, err := strconv.ParseFloat(match[1], 64)
	if err != nil || f > 100 {
		return nil
	}
	if match[2] == "" && f <= 1 {
		f *= 100
	}
	return &f
}

func parseIpApiIs(raw []byte, isDirect bool, ts int64) *model.EgressIpInfo {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	ip := fmtStr(m["ip"])
	if ip == "" {
		return nil
	}
	loc, _ := m["location"].(map[string]any)
	asnObj, _ := m["asn"].(map[string]any)
	compObj, _ := m["company"].(map[string]any)
	ipType := mapIpType(firstStr(fmtStr(compObj["type"]), fmtStr(asnObj["type"])))
	if fmtBool(m["is_mobile"]) {
		ipType = "MOBILE"
	} else if fmtBool(m["is_datacenter"]) && ipType == "UNKNOWN" {
		ipType = "DATACENTER"
	}
	isProxy := fmtBool(m["is_vpn"]) || fmtBool(m["is_proxy"]) || fmtBool(m["is_tor"])
	scorePtr := abuserPoints(fmtStr(compObj["abuser_score"]))
	if scorePtr == nil {
		scorePtr = abuserPoints(fmtStr(asnObj["abuser_score"]))
	}
	// Match Android's evaluateQuality. An abuser ratio is not a fraud score.
	nonHosting := ipType != "DATACENTER" && ipType != "UNKNOWN"
	quality := "MODERATE"
	switch {
	case fmtBool(m["is_abuser"]) || fmtBool(m["is_tor"]) || scorePtr != nil && *scorePtr >= 5:
		quality = "RISKY"
	case !isProxy && nonHosting && !fmtBool(m["is_datacenter"]) && (scorePtr == nil || *scorePtr <= 0.5):
		quality = "CLEAN"
	case !isProxy && (scorePtr == nil || *scorePtr <= 1 || nonHosting && *scorePtr <= 2):
		quality = "GOOD"
	}
	asnStr := fmtStr(asnObj["asn"])
	if asnStr != "" && !strings.HasPrefix(strings.ToUpper(asnStr), "AS") {
		asnStr = "AS" + asnStr
	}
	return &model.EgressIpInfo{
		IP:           ip,
		CountryCode:  strings.ToUpper(fmtStr(loc["country_code"])),
		Country:      fmtStr(loc["country"]),
		City:         fmtStr(loc["city"]),
		Org:          cleanOrgName(firstStr(fmtStr(compObj["name"]), fmtStr(asnObj["org"]))),
		ASN:          asnStr,
		IpType:       ipType,
		Quality:      quality,
		AbuserScore:  scorePtr,
		IsProxyOrVpn: isProxy,
		IsDirect:     isDirect,
		CheckedAtMs:  ts,
	}
}

func parseIpWhoIs(raw []byte, isDirect bool, ts int64) *model.EgressIpInfo {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || !fmtBool(m["success"]) {
		return nil
	}
	ip := fmtStr(m["ip"])
	if ip == "" {
		return nil
	}
	conn, _ := m["connection"].(map[string]any)
	asnStr := fmtStr(conn["asn"])
	if asnStr != "" && !strings.HasPrefix(strings.ToUpper(asnStr), "AS") {
		asnStr = "AS" + asnStr
	}
	return &model.EgressIpInfo{
		IP:          ip,
		CountryCode: strings.ToUpper(fmtStr(m["country_code"])),
		Country:     fmtStr(m["country"]),
		City:        fmtStr(m["city"]),
		Org:         cleanOrgName(firstStr(fmtStr(conn["org"]), fmtStr(conn["isp"]))),
		ASN:         asnStr,
		IpType:      "UNKNOWN",
		Quality:     "UNKNOWN",
		IsDirect:    isDirect,
		CheckedAtMs: ts,
	}
}

func parseIpSb(raw []byte, isDirect bool, ts int64) *model.EgressIpInfo {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	ip := fmtStr(m["ip"])
	if ip == "" {
		return nil
	}
	asnStr := fmtStr(m["asn"])
	if asnStr != "" && !strings.HasPrefix(strings.ToUpper(asnStr), "AS") {
		asnStr = "AS" + asnStr
	}
	return &model.EgressIpInfo{
		IP:          ip,
		CountryCode: strings.ToUpper(fmtStr(m["country_code"])),
		Country:     fmtStr(m["country"]),
		City:        fmtStr(m["city"]),
		Org:         cleanOrgName(firstStr(fmtStr(m["organization"]), fmtStr(m["isp"]))),
		ASN:         asnStr,
		IpType:      "UNKNOWN",
		Quality:     "UNKNOWN",
		IsDirect:    isDirect,
		CheckedAtMs: ts,
	}
}

func parseIpInfo(raw []byte, isDirect bool, ts int64) *model.EgressIpInfo {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	ip := fmtStr(m["ip"])
	if ip == "" {
		return nil
	}
	rawOrg := fmtStr(m["org"])
	return &model.EgressIpInfo{
		IP:          ip,
		CountryCode: strings.ToUpper(fmtStr(m["country"])),
		City:        fmtStr(m["city"]),
		Org:         cleanOrgName(rawOrg),
		ASN:         extractASN(rawOrg),
		IpType:      "UNKNOWN",
		Quality:     "UNKNOWN",
		IsDirect:    isDirect,
		CheckedAtMs: ts,
	}
}

func mapIpType(token string) string {
	switch strings.ToLower(strings.TrimSpace(token)) {
	case "isp", "residential":
		return "RESIDENTIAL"
	case "mobile", "cellular":
		return "MOBILE"
	case "hosting", "datacenter", "cloud":
		return "DATACENTER"
	case "business", "corporate":
		return "BUSINESS"
	case "education", "government":
		return "EDUCATION"
	default:
		return "UNKNOWN"
	}
}

func cleanOrgName(s string) string {
	s = strings.TrimSpace(leadingAsnRe.ReplaceAllString(strings.TrimSpace(s), ""))
	return s
}

func extractASN(s string) string {
	for _, f := range strings.Fields(s) {
		if strings.HasPrefix(strings.ToUpper(f), "AS") {
			return strings.ToUpper(f)
		}
	}
	return ""
}

func firstStr(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func fmtStr(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

func fmtBool(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return false
}
