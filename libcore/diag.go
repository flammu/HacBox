package libcore

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hacrubin/hacbox/core-shared/agentmcp"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/log"
)

func lookupRemoteDNS(domain, server string) (any, error) {
	instanceMu.RLock()
	ctx, inst := mainCtx, mainBox
	instanceMu.RUnlock()
	var fallback adapter.DNSTransport
	if targetTag, ok := agentmcp.ResolveDNSServerAlias(server); ok && targetTag == "dns-physical" {
		if platform := getCurrentPlatform(); platform != nil {
			fallback = &physicalDNS{
				TransportAdapter: dns.NewTransportAdapter(physicalDNSType, "dns-physical", nil),
				platform:         platform,
			}
		}
	}
	return agentmcp.DNSLookupServer(ctx, inst, domain, server, fallback)
}

func testRemoteUDP(ctx context.Context, outbound string) (any, error) {
	instanceMu.RLock()
	inst := mainBox
	instanceMu.RUnlock()
	return agentmcp.UDPTest(ctx, inst, outbound)
}

func remoteConnections(limit int, route string) ([]map[string]any, error) {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	routeFilter := strings.ToLower(strings.TrimSpace(route))
	if routeFilter != "" && routeFilter != "all" && routeFilter != "proxy" && routeFilter != "direct" {
		return nil, agentmcp.ErrInvalid
	}
	instanceMu.RLock()
	tracker := mainTracker
	instanceMu.RUnlock()
	if tracker == nil {
		return []map[string]any{}, nil
	}
	// Snapshot only safe fields and counters. Never trigger JNI owner lookups,
	// leak client source addresses, or retain live tracker entries.
	tracker.mu.RLock()
	conns := make([]ConnectionSnapshot, 0, min(limit, len(tracker.active)))
	for _, e := range tracker.active {
		direct := e.isDirect || isDirectOutbound(e.outbound)
		if routeFilter == "proxy" && direct {
			continue
		}
		if routeFilter == "direct" && !direct {
			continue
		}
		conns = append(conns, ConnectionSnapshot{
			ID:           e.id,
			Network:      e.network,
			Destination:  e.destination,
			Domain:       e.domain,
			Protocol:     e.protocol,
			IsDirect:     direct,
			Outbound:     tracker.tagNames.Label(e.outbound),
			OutboundType: e.outboundType,
			Chains:       tracker.tagNames.Chain(e.chains),
			Inbound:      e.inbound,
			FakeIP:       e.fakeIP,
			Rule:         e.rule,
			Process:      e.process,
			StartTimeMs:  e.startTimeMs,
			Upload:       e.upload.Load(),
			Download:     e.download.Load(),
		})
		if len(conns) == limit {
			break
		}
	}
	tracker.mu.RUnlock()
	sort.Slice(conns, func(i, j int) bool { return conns[i].StartTimeMs > conns[j].StartTimeMs })
	nowMs := time.Now().UnixMilli()
	result := make([]map[string]any, 0, len(conns))
	for _, c := range conns {
		hostMask, port := agentmcp.MaskDestination(c.Destination, c.Domain)
		row := map[string]any{
			"id":                    c.ID,
			"network":               agentmcp.Label(c.Network),
			"protocol":              agentmcp.Label(c.Protocol),
			"outbound":              agentmcp.Label(c.Outbound),
			"isDirect":              c.IsDirect,
			"destinationHostMasked": hostMask,
			"ruleType":              agentmcp.RuleKind(c.Rule),
			"startTimeMs":           c.StartTimeMs,
			"upload":                c.Upload,
			"download":              c.Download,
		}
		if c.StartTimeMs > 0 && nowMs >= c.StartTimeMs {
			row["durationMs"] = nowMs - c.StartTimeMs
		}
		if port > 0 {
			row["destinationPort"] = int(port)
		}
		if c.Process != "" {
			row["processName"] = agentmcp.Label(c.Process)
		}
		if c.Inbound != "" {
			row["inbound"] = agentmcp.Label(c.Inbound)
		}
		if c.OutboundType != "" {
			row["outboundType"] = agentmcp.Label(c.OutboundType)
		}
		if len(c.Chains) > 0 {
			chainLabels := make([]string, 0, len(c.Chains))
			for _, hop := range c.Chains {
				chainLabels = append(chainLabels, agentmcp.Label(hop))
			}
			row["chains"] = chainLabels
		}
		if c.FakeIP {
			row["fakeIp"] = true
		}
		result = append(result, row)
	}
	return result, nil
}

func remoteLogs(level string, limit int) (any, error) {
	if limit <= 0 {
		limit = 100
	}
	parsed, err := log.ParseLevel(strings.ToLower(level))
	if level != "" && err != nil {
		n, e := strconv.Atoi(level)
		if e != nil || n < 0 || n > int(log.LevelTrace) {
			return nil, agentmcp.ErrInvalid
		}
		parsed = log.Level(n)
	}
	entries := make([]LogEntry, 0, min(limit, 200))
	globalLogHub.mu.RLock()

	for i := 0; i < globalLogHub.count && len(entries) < limit; i++ {
		e := globalLogHub.entries[(globalLogHub.head+globalLogHub.count+maxBufferedLogs-1-i)%maxBufferedLogs]
		if level != "" && int32(parsed) != e.Level {
			continue
		}
		entries = append(entries, e)
	}
	globalLogHub.mu.RUnlock()
	result := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		reason, summary := agentmcp.LogReason(e.Message)
		result = append(result, map[string]any{"level": e.Level, "timestampMs": e.TimestampMs, "reasonCode": reason, "message": summary})
	}
	return result, nil
}
