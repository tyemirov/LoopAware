package api

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBlockedOriginBackoffDoublesTheWaitForEachNewOrigin(testingT *testing.T) {
	backoff := newBlockedOriginBackoff()
	now := time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)
	require.True(testingT, backoff.admit("client", "https://site0.example", now))
	for number, wait := range []time.Duration{1, 2, 4, 8, 16, 32, 64, 128, 256, 512, 1024, 2048, 3600, 3600} {
		origin := fmt.Sprintf("https://site%d.example", number+1)
		now = now.Add(wait*time.Second - time.Nanosecond)
		require.False(testingT, backoff.admit("client", origin, now), "before the wait of %d seconds", wait)
		now = now.Add(time.Nanosecond)
		require.True(testingT, backoff.admit("client", origin, now), "after the wait of %d seconds", wait)
	}

	require.True(testingT, backoff.admit("other client", "https://other.example", now), "each client has its own wait")
	now = now.Add(blockedOriginBackoffReset)
	require.True(testingT, backoff.admit("client", "https://later.example", now))
	require.True(testingT, backoff.admit("client", "https://next.example", now.Add(blockedOriginFirstWait)), "a quiet client starts again with the first wait")
}

func TestBlockedOriginBackoffAdmitsTheLastOriginAgain(testingT *testing.T) {
	backoff := newBlockedOriginBackoff()
	now := time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)
	for range 4 {
		require.True(testingT, backoff.admit("client", "https://www.example", now))
	}
	require.True(testingT, backoff.admit("client", "https://staging.example", now.Add(blockedOriginFirstWait)), "a repeated origin does not add to the wait")
	require.False(testingT, backoff.admit("client", "https://www.example", now.Add(blockedOriginFirstWait)))
}

func TestBlockedOriginClientNameGroupsAnIPv6Network(testingT *testing.T) {
	name := blockedOriginClientName("site", "2001:db8:1:2::1")
	require.Equal(testingT, name, blockedOriginClientName("site", "2001:db8:1:2:ffff::9"))
	require.NotEqual(testingT, name, blockedOriginClientName("site", "2001:db8:1:3::1"))
	require.NotEqual(testingT, name, blockedOriginClientName("other site", "2001:db8:1:2::1"))
	require.NotEqual(testingT, blockedOriginClientName("site", "192.0.2.1"), blockedOriginClientName("site", "192.0.2.2"))
}

func TestBlockedOriginBackoffBoundsTheStoredClients(testingT *testing.T) {
	backoff := newBlockedOriginBackoff()
	start := time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)
	for number := range publicMaxRateCounterEntries + 1 {
		require.True(testingT, backoff.admit(fmt.Sprintf("client %d", number), "https://www.example", start.Add(time.Duration(number))))
	}
	require.Len(testingT, backoff.clientsByName, publicMaxRateCounterEntries)
	require.NotContains(testingT, backoff.clientsByName, "client 0")

	require.True(testingT, backoff.admit("late client", "https://www.example", start.Add(blockedOriginBackoffReset+time.Second)))
	require.Len(testingT, backoff.clientsByName, 1)
}
