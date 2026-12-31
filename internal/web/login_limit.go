package web

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/netip"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// unknownAccountPasswordHash is compared when no account matches the email, so
// the response time does not reveal which emails exist. It is the hash of a
// random password nobody knows, with the same cost as real accounts.
const unknownAccountPasswordHash = "$2a$10$LD2ivv9nwtyjLPOjAjyUgeKDPrO/EudKEPxmIVIj8lyGWAgR6GqTG"

// loginLimit lets free failures through, then doubles the wait after each one.
type loginLimit struct {
	free     int
	firstGap time.Duration
	maxGap   time.Duration
}

var (
	// Anyone can fail on purpose for somebody else's account, so the longest
	// wait stays short enough not to lock its owner out for good.
	accountLoginLimit = loginLimit{free: 5, firstGap: time.Second, maxGap: time.Minute}
	// Many users can share one address behind a proxy or a NAT.
	addressLoginLimit = loginLimit{free: 20, firstGap: time.Second, maxGap: 5 * time.Second}
)

const (
	loginLimiterMemory     = 15 * time.Minute
	loginLimiterMaxEntries = 10_000
)

func (l loginLimit) gap(failures int) time.Duration {
	if failures < l.free {
		return 0
	}
	gap := l.firstGap
	for range failures - l.free {
		if gap *= 2; gap >= l.maxGap {
			return l.maxGap
		}
	}
	return gap
}

type loginLimiterKey [sha256.Size]byte

type loginLimiterEntry struct {
	failures int
	last     time.Time
	next     time.Time
}

// loginLimiter keeps recent sign-in failures in memory. The zero value is ready
// to use.
type loginLimiter struct {
	mu      sync.Mutex
	entries map[loginLimiterKey]*loginLimiterEntry
	now     func() time.Time // Defaults to time.Now.
}

// attempt counts one attempt as a failure before the password is checked, so
// parallel requests cannot all slip through. It returns how long to wait when
// the attempt is refused; a refused attempt is not counted.
func (l *loginLimiter) attempt(account, address loginLimiterKey) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.time()
	accountEntry, addressEntry := l.entry(account, now), l.entry(address, now)
	if wait := max(accountEntry.next.Sub(now), addressEntry.next.Sub(now)); wait > 0 {
		return wait
	}
	accountEntry.fail(accountLoginLimit, now)
	addressEntry.fail(addressLoginLimit, now)
	return 0
}

// succeeded clears the account and takes back the attempt counted for the
// address. Earlier failures of the address are kept: signing in to one's own
// account must not give new free attempts on others.
func (l *loginLimiter) succeeded(account, address loginLimiterKey) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, account)
	if entry := l.entries[address]; entry != nil && entry.failures > 0 {
		entry.failures--
		entry.next = time.Time{}
	}
}

func (e *loginLimiterEntry) fail(limit loginLimit, now time.Time) {
	e.failures++
	e.last = now
	e.next = now.Add(limit.gap(e.failures))
}

func (l *loginLimiter) time() time.Time {
	if l.now != nil {
		return l.now()
	}
	return time.Now()
}

func (l *loginLimiter) entry(key loginLimiterKey, now time.Time) *loginLimiterEntry {
	entry := l.entries[key]
	if entry != nil && now.Sub(entry.last) < loginLimiterMemory {
		return entry
	}
	if l.entries == nil {
		l.entries = make(map[loginLimiterKey]*loginLimiterEntry)
	}
	if entry == nil && len(l.entries) >= loginLimiterMaxEntries {
		l.makeRoom(now)
	}
	entry = &loginLimiterEntry{last: now}
	l.entries[key] = entry
	return entry
}

// makeRoom drops expired entries, or the least recently used one.
func (l *loginLimiter) makeRoom(now time.Time) {
	var oldest loginLimiterKey
	var oldestLast time.Time
	for key, entry := range l.entries {
		if now.Sub(entry.last) >= loginLimiterMemory {
			delete(l.entries, key)
			continue
		}
		if oldestLast.IsZero() || entry.last.Before(oldestLast) {
			oldest, oldestLast = key, entry.last
		}
	}
	if len(l.entries) >= loginLimiterMaxEntries {
		delete(l.entries, oldest)
	}
}

func loginAccountKey(email string) loginLimiterKey {
	return sha256.Sum256([]byte("account:" + strings.ToLower(strings.TrimSpace(email))))
}

func loginAddressKey(r *http.Request) loginLimiterKey {
	return sha256.Sum256([]byte("address:" + clientNetwork(r)))
}

// clientNetwork identifies where a request comes from: an IPv4 address or an
// IPv6 /64. The last X-Forwarded-For entry is the one written by the closest
// proxy; it is only read when the peer is local, because remote clients can send
// any value.
func clientNetwork(r *http.Request) string {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	address := peer.Addr().Unmap()
	if address.IsLoopback() || address.IsPrivate() {
		if values := r.Header.Values("X-Forwarded-For"); len(values) > 0 {
			hops := strings.Split(values[len(values)-1], ",")
			if forwarded, err := netip.ParseAddr(strings.TrimSpace(hops[len(hops)-1])); err == nil {
				address = forwarded.Unmap()
			}
		}
	}
	address = address.WithZone("")
	if address.Is6() {
		if prefix, err := address.Prefix(64); err == nil {
			return prefix.String()
		}
	}
	return address.String()
}

// mqttPasswordChecks caps the bcrypt work the broker can request at once, for
// example when a whole fleet reconnects. There is no limit per username: anyone
// could use it to cut off a device.
var mqttPasswordChecks = make(chan struct{}, runtime.GOMAXPROCS(0))

func mqttPasswordMatches(ctx context.Context, slots chan struct{}, passwordHash, password string) bool {
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	defer func() { <-slots }()
	return bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(password)) == nil
}
