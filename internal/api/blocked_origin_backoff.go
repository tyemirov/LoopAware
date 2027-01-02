package api

import (
	"net/netip"
	"sync"
	"time"
)

const (
	blockedOriginBackoffScope = "blocked-origin"
	blockedOriginFirstWait    = time.Second
	blockedOriginMaxWait      = time.Hour
	// blockedOriginBackoffReset is longer than the maximum wait, so a client that
	// sends new origins as soon as it can keeps the maximum wait.
	blockedOriginBackoffReset = 2 * blockedOriginMaxWait
)

// blockedOriginBackoff slows a client that sends many new origins to one site.
// Each admitted origin doubles the wait before the next new origin.
type blockedOriginBackoff struct {
	mutex         sync.Mutex
	clientsByName map[string]blockedOriginClient
}

type blockedOriginClient struct {
	origin     string
	admittedAt time.Time
	wait       time.Duration
}

// blockedOriginClientName names a client by its site and address. One IPv6 host
// can use each address of its /64 network, so the whole network is one client.
func blockedOriginClientName(siteID string, clientIP string) string {
	if address, err := netip.ParseAddr(clientIP); err == nil && address.Is6() {
		clientIP = netip.PrefixFrom(address, 64).Masked().String()
	}
	return publicRateKey(blockedOriginBackoffScope, siteID, clientIP)
}

func newBlockedOriginBackoff() *blockedOriginBackoff {
	return &blockedOriginBackoff{clientsByName: make(map[string]blockedOriginClient)}
}

// admit reports whether the origin of the client can be stored now. The last
// admitted origin does not wait, because one page can load several collectors.
func (backoff *blockedOriginBackoff) admit(clientName string, origin string, now time.Time) bool {
	backoff.mutex.Lock()
	defer backoff.mutex.Unlock()

	client, known := backoff.clientsByName[clientName]
	if known && now.Sub(client.admittedAt) >= blockedOriginBackoffReset {
		delete(backoff.clientsByName, clientName)
		known = false
	}
	if !known {
		backoff.makeRoom(now)
		backoff.clientsByName[clientName] = blockedOriginClient{origin: origin, admittedAt: now, wait: blockedOriginFirstWait}
		return true
	}
	if client.origin == origin {
		return true
	}
	if now.Sub(client.admittedAt) < client.wait {
		return false
	}
	backoff.clientsByName[clientName] = blockedOriginClient{origin: origin, admittedAt: now, wait: min(2*client.wait, blockedOriginMaxWait)}
	return true
}

// makeRoom removes the clients that no longer wait and, when the map is still
// full, the client with the oldest admitted origin.
func (backoff *blockedOriginBackoff) makeRoom(now time.Time) {
	oldestName := ""
	for clientName, client := range backoff.clientsByName {
		if now.Sub(client.admittedAt) >= blockedOriginBackoffReset {
			delete(backoff.clientsByName, clientName)
			continue
		}
		if oldestName == "" || client.admittedAt.Before(backoff.clientsByName[oldestName].admittedAt) {
			oldestName = clientName
		}
	}
	if len(backoff.clientsByName) >= publicMaxRateCounterEntries {
		delete(backoff.clientsByName, oldestName)
	}
}
