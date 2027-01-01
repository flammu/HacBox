package outboundgroup

import (
	"sync"
	"sync/atomic"
)

var (
	groupsRevision atomic.Uint64
	screenOff      atomic.Bool

	screenListenerMu   sync.Mutex
	screenListenerNext uint64
	screenListeners    = make(map[uint64]func(bool))
)

// GroupsRevision returns a monotonically increasing revision counter that advances
// whenever outbound group selections, Smart active leaf, candidate sets, or probe
// latencies change. Cheap atomic load safe for high-frequency stats polling.
func GroupsRevision() uint64 {
	return groupsRevision.Load()
}

// BumpGroupsRevision advances the outbound group revision counter.
func BumpGroupsRevision() uint64 {
	return groupsRevision.Add(1)
}

// IsScreenInteractive reports whether the device screen is considered interactive.
// Defaults to true so desktop builds and Go unit tests probe normally.
func IsScreenInteractive() bool {
	return !screenOff.Load()
}

// SetScreenInteractive toggles screen-interactive mode for background outbound group
// probes (Smart, URLTestGroup, Fallback). When active is false, periodic probe tickers
// pause and in-flight Smart probes are cancelled to avoid screen-off radio wakeups.
func SetScreenInteractive(active bool) {
	prevOff := screenOff.Swap(!active)
	if prevOff == !active {
		return
	}
	screenListenerMu.Lock()
	callbacks := make([]func(bool), 0, len(screenListeners))
	for _, fn := range screenListeners {
		callbacks = append(callbacks, fn)
	}
	screenListenerMu.Unlock()
	for _, fn := range callbacks {
		fn(active)
	}
}

func registerScreenListener(fn func(bool)) uint64 {
	screenListenerMu.Lock()
	screenListenerNext++
	id := screenListenerNext
	screenListeners[id] = fn
	screenListenerMu.Unlock()
	return id
}

func unregisterScreenListener(id uint64) {
	if id == 0 {
		return
	}
	screenListenerMu.Lock()
	delete(screenListeners, id)
	screenListenerMu.Unlock()
}
