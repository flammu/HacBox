package agentmcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	coreruntime "github.com/hacrubin/hacbox/core-shared/runtime"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing/service"
)

const (
	defaultBandwidthDownloadBytes = int64(10 << 20) // 10 MiB
	minBandwidthDownloadBytes     = int64(1 << 20)  // 1 MiB
	maxBandwidthDownloadBytes     = int64(50 << 20) // 50 MiB

	defaultBandwidthUploadBytes = int64(2 << 20)   // 2 MiB
	minBandwidthUploadBytes     = int64(256 << 10) // 256 KiB
	maxBandwidthUploadBytes     = int64(20 << 20)  // 20 MiB

	defaultBandwidthDurationSec = 8
	minBandwidthDurationSec     = 2
	maxBandwidthDurationSec     = 15

	defaultBandwidthStreams = 1
	maxBandwidthStreams     = 4

	defaultCloudflareDownURL = "https://speed.cloudflare.com/__down"
	defaultCloudflareUpURL   = "https://speed.cloudflare.com/__up"
)

// BandwidthOptions controls a bounded proxy throughput test.
type BandwidthOptions struct {
	Outbound    string `json:"outbound"`
	Direction   string `json:"direction"`   // "download" (default) | "upload" | "both"
	Bytes       int64  `json:"bytes"`       // download target bytes (1 MiB .. 50 MiB, default 10 MiB)
	UploadBytes int64  `json:"uploadBytes"` // upload target bytes (256 KiB .. 20 MiB, default 2 MiB)
	DurationSec int    `json:"durationSec"` // per-direction wall-clock budget (2..15s, default 8s)
	Streams     int    `json:"streams"`     // concurrent HTTP streams (1..4, default 1)
	URL         string `json:"url"`         // optional custom public HTTP(S) download URL
}

var bandwidthBusy atomic.Bool

type zeroByteReader struct{}

func (zeroByteReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

type countingReader struct {
	r     io.Reader
	total *atomic.Int64
	sent  atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.sent.Add(int64(n))
		c.total.Add(int64(n))
	}
	return n, err
}

func normalizeBandwidthOptions(opts BandwidthOptions) (BandwidthOptions, error) {
	opts.Direction = strings.ToLower(strings.TrimSpace(opts.Direction))
	if opts.Direction == "" {
		opts.Direction = "download"
	}
	switch opts.Direction {
	case "download", "upload", "both":
	default:
		return opts, ErrInvalid
	}
	if opts.Bytes == 0 {
		opts.Bytes = defaultBandwidthDownloadBytes
	}
	if opts.Bytes < minBandwidthDownloadBytes || opts.Bytes > maxBandwidthDownloadBytes {
		return opts, ErrInvalid
	}
	if opts.UploadBytes == 0 {
		opts.UploadBytes = defaultBandwidthUploadBytes
	}
	if opts.UploadBytes < minBandwidthUploadBytes || opts.UploadBytes > maxBandwidthUploadBytes {
		return opts, ErrInvalid
	}
	if opts.DurationSec == 0 {
		opts.DurationSec = defaultBandwidthDurationSec
	}
	if opts.DurationSec < minBandwidthDurationSec || opts.DurationSec > maxBandwidthDurationSec {
		return opts, ErrInvalid
	}
	if opts.Streams == 0 {
		opts.Streams = defaultBandwidthStreams
	}
	if opts.Streams < 1 || opts.Streams > maxBandwidthStreams {
		return opts, ErrInvalid
	}
	opts.URL = strings.TrimSpace(opts.URL)
	if opts.URL != "" {
		if len(opts.URL) > 4096 || opts.Direction != "download" {
			return opts, ErrInvalid
		}
		parsed, err := url.Parse(opts.URL)
		if err != nil || !probeURL(parsed) {
			return opts, ErrInvalid
		}
	}
	return opts, nil
}

func roundMbps(bytes int64, dur time.Duration) float64 {
	if bytes <= 0 || dur <= 0 {
		return 0
	}
	mbps := (float64(bytes) * 8.0) / (dur.Seconds() * 1_000_000.0)
	return math.Round(mbps*100) / 100
}

// BandwidthTest measures download and/or upload throughput through a chosen outbound using
// bounded SSRF-safe public HTTP streams (defaulting to Cloudflare's speed-test endpoint).
func BandwidthTest(ctx context.Context, inst *box.Box, opts BandwidthOptions) (any, error) {
	if ctx == nil || inst == nil || inst.Outbound() == nil {
		return nil, unavailable
	}
	norm, err := normalizeBandwidthOptions(opts)
	if err != nil {
		return nil, ErrInvalid
	}
	ob := inst.Outbound().Default()
	if norm.Outbound != "" {
		ob, _ = inst.Outbound().Outbound(probeTag(norm.Outbound))
	}
	if ob == nil {
		return nil, ErrInvalid
	}
	if !bandwidthBusy.CompareAndSwap(false, true) {
		return map[string]any{
			"outbound":  Label(ob.Tag()),
			"direction": norm.Direction,
			"streams":   norm.Streams,
			"success":   false,
			"error":     "busy",
		}, nil
	}
	defer bandwidthBusy.Store(false)

	totalBudget := time.Duration(norm.DurationSec+3) * time.Second
	if norm.Direction == "both" {
		totalBudget = time.Duration(norm.DurationSec*2+4) * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, totalBudget)
	defer cancel()

	router := service.FromContext[adapter.DNSRouter](runCtx)
	mgr := service.FromContext[adapter.DNSTransportManager](runCtx)
	dnsOpts := probeDNSOptions(mgr, ob.Type() == "direct" || coreruntime.IsDirectOutbound(ob, "tcp"))
	lookup := func(lctx context.Context, host string) ([]netip.Addr, error) {
		if router == nil {
			return nil, unavailable
		}
		ips, err := router.Lookup(lctx, host, dnsOpts)
		if mgr != nil && mgr.FakeIP() != nil && mgr.FakeIP().Store() != nil {
			for _, ip := range ips {
				if mgr.FakeIP().Store().Contains(ip) {
					return nil, ErrInvalid
				}
			}
		}
		return ips, err
	}
	client := probeClient(runCtx, lookup, ob.DialContext)
	client.Timeout = time.Duration(norm.DurationSec+2) * time.Second

	downURL := norm.URL
	if downURL == "" {
		perStream := max(int64(256<<10), norm.Bytes/int64(norm.Streams))
		downURL = fmt.Sprintf("%s?bytes=%d", defaultCloudflareDownURL, perStream)
	}
	return runBandwidthTest(runCtx, client, ob.Tag(), norm, downURL, defaultCloudflareUpURL)
}

type phaseResult struct {
	bytes        int64
	duration     time.Duration
	ttfbMs       int64
	avgMbps      float64
	peakMbps     float64
	host         string
	errCode      string
	invalidInput bool
}

func runBandwidthTest(
	ctx context.Context,
	client *http.Client,
	tag string,
	opts BandwidthOptions,
	downURL string,
	upURL string,
) (any, error) {
	out := map[string]any{
		"outbound":  Label(tag),
		"direction": opts.Direction,
		"streams":   opts.Streams,
		"success":   false,
	}

	// Keep both measurements visible if only one requested direction succeeded.
	var firstErr string
	recordPhase := func(direction string, res phaseResult) {
		if res.bytes > 0 {
			return
		}
		code := res.errCode
		if code == "" {
			code = "connection"
		}
		out[direction+"Error"] = code
		if firstErr == "" {
			firstErr = code
		}
	}
	var firstTTFB int64 = -1

	if opts.Direction == "download" || opts.Direction == "both" {
		res := measureDownloadPhase(ctx, client, downURL, opts.Bytes, opts.Streams, time.Duration(opts.DurationSec)*time.Second)
		if res.invalidInput {
			return nil, ErrInvalid
		}
		if res.host != "" {
			out["urlHost"] = Label(res.host)
		}
		if res.ttfbMs >= 0 {
			firstTTFB = res.ttfbMs
		}
		out["bytesDownloaded"] = res.bytes
		out["downloadDurationMs"] = res.duration.Milliseconds()
		out["downloadMbps"] = res.avgMbps
		out["peakDownloadMbps"] = res.peakMbps
		recordPhase("download", res)
	}

	if opts.Direction == "upload" || opts.Direction == "both" {
		res := measureUploadPhase(ctx, client, upURL, opts.UploadBytes, opts.Streams, time.Duration(opts.DurationSec)*time.Second)
		if res.invalidInput {
			return nil, ErrInvalid
		}
		if _, hasHost := out["urlHost"]; !hasHost && res.host != "" {
			out["urlHost"] = Label(res.host)
		}
		if firstTTFB < 0 && res.ttfbMs >= 0 {
			firstTTFB = res.ttfbMs
		}
		out["bytesUploaded"] = res.bytes
		out["uploadDurationMs"] = res.duration.Milliseconds()
		out["uploadMbps"] = res.avgMbps
		out["peakUploadMbps"] = res.peakMbps
		recordPhase("upload", res)
	}

	if firstTTFB >= 0 {
		out["ttfbMs"] = firstTTFB
	}
	out["success"] = firstErr == ""
	if firstErr != "" {
		out["error"] = firstErr
	}
	return out, nil
}

func measureDownloadPhase(
	parent context.Context,
	client *http.Client,
	rawURL string,
	totalCap int64,
	streams int,
	budget time.Duration,
) phaseResult {
	parsed, err := url.Parse(rawURL)
	if err != nil || !probeURL(parsed) {
		return phaseResult{invalidInput: true}
	}
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()

	perStreamCap := max(int64(256<<10), (totalCap+int64(streams)-1)/int64(streams))
	var (
		totalBytes   atomic.Int64
		firstByteNs  atomic.Int64
		invalidFound atomic.Bool
		errMu        sync.Mutex
		phaseErr     string
		wg           sync.WaitGroup
	)
	started := time.Now()

	// Sample 250ms buckets for sustained peak Mbps and steady-state ramp exclusion.
	var (
		peakMbps    float64
		warmupBytes int64
		warmupAt    time.Time
		sampleDone  = make(chan struct{})
	)
	go func() {
		defer close(sampleDone)
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		prevBytes := int64(0)
		prevAt := started
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				cur := totalBytes.Load()
				if cur <= 0 {
					prevAt = now
					continue
				}
				if warmupAt.IsZero() && firstByteNs.Load() > 0 {
					firstAt := time.Unix(0, firstByteNs.Load())
					if now.Sub(firstAt) >= 250*time.Millisecond {
						warmupAt = now
						warmupBytes = cur
					}
				}
				if delta := cur - prevBytes; delta > 0 {
					if m := roundMbps(delta, now.Sub(prevAt)); m > peakMbps {
						peakMbps = m
					}
				}
				prevBytes = cur
				prevAt = now
			}
		}
	}()

	for range streams {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
			if reqErr != nil {
				invalidFound.Store(true)
				return
			}
			req.Header.Set("Cache-Control", "no-cache")
			res, doErr := client.Do(req)
			if doErr != nil {
				if errors.Is(doErr, ErrInvalid) {
					invalidFound.Store(true)
					return
				}
				errMu.Lock()
				if phaseErr == "" {
					if errors.Is(doErr, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
						phaseErr = "timeout"
					} else {
						phaseErr = "connection"
					}
				}
				errMu.Unlock()
				return
			}
			defer res.Body.Close()
			if res.StatusCode < 200 || res.StatusCode >= 300 {
				errMu.Lock()
				if phaseErr == "" {
					phaseErr = "provider"
				}
				errMu.Unlock()
				return
			}
			buf := make([]byte, 32<<10)
			var streamRead int64
			for streamRead < perStreamCap {
				if ctx.Err() != nil {
					break
				}
				remain := perStreamCap - streamRead
				chunk := buf
				if remain < int64(len(chunk)) {
					chunk = chunk[:remain]
				}
				n, readErr := res.Body.Read(chunk)
				if n > 0 {
					firstByteNs.CompareAndSwap(0, time.Now().UnixNano())
					streamRead += int64(n)
					if totalBytes.Add(int64(n)) >= totalCap {
						cancel()
						break
					}
				}
				if readErr != nil {
					if readErr != io.EOF && totalBytes.Load() == 0 {
						errMu.Lock()
						if phaseErr == "" {
							if errors.Is(ctx.Err(), context.DeadlineExceeded) {
								phaseErr = "timeout"
							} else {
								phaseErr = "connection"
							}
						}
						errMu.Unlock()
					}
					break
				}
			}
		}()
	}

	wg.Wait()
	cancel()
	<-sampleDone

	if invalidFound.Load() {
		return phaseResult{invalidInput: true}
	}
	finished := time.Now()
	bytes := totalBytes.Load()
	ttfbMs := int64(-1)
	transferDur := finished.Sub(started)
	if fb := firstByteNs.Load(); fb > 0 {
		firstAt := time.Unix(0, fb)
		ttfbMs = max(int64(0), firstAt.Sub(started).Milliseconds())
		if d := finished.Sub(firstAt); d > 0 {
			transferDur = d
		}
	}
	avgMbps := roundMbps(bytes, transferDur)
	if !warmupAt.IsZero() && finished.Sub(warmupAt) >= 1200*time.Millisecond && bytes > warmupBytes {
		// Steady-state throughput after initial TCP slow-start ramp.
		avgMbps = roundMbps(bytes-warmupBytes, finished.Sub(warmupAt))
	}
	if peakMbps < avgMbps {
		peakMbps = avgMbps
	}
	return phaseResult{
		bytes:    bytes,
		duration: transferDur,
		ttfbMs:   ttfbMs,
		avgMbps:  avgMbps,
		peakMbps: peakMbps,
		host:     parsed.Hostname(),
		errCode:  phaseErr,
	}
}

func measureUploadPhase(
	parent context.Context,
	client *http.Client,
	rawURL string,
	totalCap int64,
	streams int,
	budget time.Duration,
) phaseResult {
	parsed, err := url.Parse(rawURL)
	if err != nil || !probeURL(parsed) {
		return phaseResult{invalidInput: true}
	}
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()

	perStreamCap := max(int64(64<<10), totalCap/int64(streams))
	var (
		totalBytes    atomic.Int64
		acceptedBytes atomic.Int64
		firstRespNs   atomic.Int64
		invalidFound  atomic.Bool
		errMu         sync.Mutex
		phaseErr      string
		wg            sync.WaitGroup
	)
	started := time.Now()
	var (
		peakMbps   float64
		sampleDone = make(chan struct{})
	)
	go func() {
		defer close(sampleDone)
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		prevBytes := int64(0)
		prevAt := started
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				cur := totalBytes.Load()
				if delta := cur - prevBytes; delta > 0 {
					if m := roundMbps(delta, now.Sub(prevAt)); m > peakMbps {
						peakMbps = m
					}
				}
				prevBytes = cur
				prevAt = now
			}
		}
	}()

	for range streams {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body := &countingReader{
				r:     io.LimitReader(zeroByteReader{}, perStreamCap),
				total: &totalBytes,
			}
			req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, body)
			if reqErr != nil {
				invalidFound.Store(true)
				return
			}
			req.ContentLength = perStreamCap
			req.Header.Set("Content-Type", "application/octet-stream")
			res, doErr := client.Do(req)
			if doErr != nil {
				if errors.Is(doErr, ErrInvalid) {
					invalidFound.Store(true)
					return
				}
				errMu.Lock()
				if phaseErr == "" {
					if errors.Is(doErr, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
						phaseErr = "timeout"
					} else {
						phaseErr = "connection"
					}
				}
				errMu.Unlock()
				return
			}
			defer res.Body.Close()
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
			firstRespNs.CompareAndSwap(0, time.Now().UnixNano())
			// Reading the request body only measures bytes offered to the transport.
			if res.StatusCode >= 200 && res.StatusCode < 300 {
				acceptedBytes.Add(body.sent.Load())
			} else {
				errMu.Lock()
				if phaseErr == "" {
					phaseErr = "provider"
				}
				errMu.Unlock()
			}
		}()
	}

	wg.Wait()
	cancel()
	<-sampleDone

	if invalidFound.Load() {
		return phaseResult{invalidInput: true}
	}
	finished := time.Now()
	bytes := acceptedBytes.Load()
	if bytes == 0 {
		peakMbps = 0
	}
	dur := finished.Sub(started)
	ttfbMs := int64(-1)
	if fr := firstRespNs.Load(); fr > 0 {
		ttfbMs = max(int64(0), time.Unix(0, fr).Sub(started).Milliseconds())
	}
	avgMbps := roundMbps(bytes, dur)
	if peakMbps < avgMbps {
		peakMbps = avgMbps
	}
	return phaseResult{
		bytes:    bytes,
		duration: dur,
		ttfbMs:   ttfbMs,
		avgMbps:  avgMbps,
		peakMbps: peakMbps,
		host:     parsed.Hostname(),
		errCode:  phaseErr,
	}
}
