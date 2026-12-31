package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"anchor/internal/domain"

	"golang.org/x/crypto/bcrypt"
)

func loginRequest(email, password, remote string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(url.Values{"email": {email}, "password": {password}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = remote
	return req
}

func loginTestServer(t *testing.T) (*Server, func(email, password, remote string) *httptest.ResponseRecorder) {
	t.Helper()
	ctx := context.Background()
	store, _, _ := testAPIStore(t, ctx)
	t.Cleanup(func() { store.Close() })
	hash, err := bcrypt.GenerateFromPassword([]byte("right-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	if _, err := store.CreateUser(ctx, domain.User{Email: "user@example.com", Name: "User", PasswordHash: string(hash)}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	server := testServerWithTemplates(t, store)
	return server, func(email, password, remote string) *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		server.loginPost(res, loginRequest(email, password, remote))
		return res
	}
}

func TestLoginSlowsDownPasswordGuessing(t *testing.T) {
	t.Parallel()

	server, login := loginTestServer(t)

	// Parallel guesses must not all be checked, whatever address they use.
	var wait sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for i := range 30 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			res := login("user@example.com", "wrong", "203.0.113."+strconv.Itoa(i)+":1000")
			mu.Lock()
			codes[res.Code]++
			mu.Unlock()
		}()
	}
	wait.Wait()
	if codes[http.StatusOK] > 6 || codes[http.StatusTooManyRequests] < 24 {
		t.Fatalf("expected about 5 checked guesses out of 30, got %v", codes)
	}

	res := login(" User@Example.com ", "right-password", "198.51.100.1:1000")
	if res.Code != http.StatusTooManyRequests || !strings.Contains(res.Body.String(), "Too many sign-in attempts") {
		t.Fatalf("expected the account to be slowed down, got %d", res.Code)
	}
	if seconds, err := strconv.Atoi(res.Header().Get("Retry-After")); err != nil || seconds < 1 || seconds > 60 {
		t.Fatalf("unexpected Retry-After %q", res.Header().Get("Retry-After"))
	}

	// The owner gets in once the delay has passed, and the count starts again.
	server.loginAttempts.now = func() time.Time { return time.Now().Add(time.Minute) }
	for range 10 {
		if res := login("user@example.com", "right-password", "198.51.100.1:1000"); res.Code != http.StatusSeeOther {
			t.Fatalf("expected a successful login, got %d", res.Code)
		}
	}
}

func TestLoginLimiterDelays(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	limiter := loginLimiter{now: func() time.Time { return now }}
	key := func(name string) loginLimiterKey { return loginAccountKey(name) }

	for i := range 4 {
		if wait := limiter.attempt(key("a"), key("ip-a")); wait != 0 {
			t.Fatalf("attempt %d refused for %s", i+1, wait)
		}
	}
	for _, want := range []time.Duration{1, 2, 4, 8, 16, 32, 60, 60} {
		if wait := limiter.attempt(key("a"), key("ip-a")); wait != 0 {
			t.Fatalf("attempt refused for %s", wait)
		}
		// Refused attempts must not extend the delay.
		for range 3 {
			if wait := limiter.attempt(key("a"), key("ip-b")); wait != want*time.Second {
				t.Fatalf("expected a %ds wait, got %s", want, wait)
			}
		}
		now = now.Add(want * time.Second)
	}
	now = now.Add(loginLimiterMemory)
	limiter.attempt(key("a"), key("ip-a"))
	if wait := limiter.attempt(key("a"), key("ip-a")); wait != 0 {
		t.Fatalf("old failures were not forgotten: %s", wait)
	}

	// One address trying many accounts is slowed down too, and signing in to an
	// account of its own does not reset it.
	for i := range addressLoginLimit.free {
		if wait := limiter.attempt(key("spray-"+strconv.Itoa(i)), key("ip-c")); wait != 0 {
			t.Fatalf("spray attempt %d refused for %s", i+1, wait)
		}
	}
	if wait := limiter.attempt(key("other"), key("ip-c")); wait == 0 {
		t.Fatal("expected the address to be slowed down")
	}
	now = now.Add(addressLoginLimit.maxGap)
	limiter.attempt(key("own"), key("ip-c"))
	limiter.succeeded(key("own"), key("ip-c"))
	limiter.attempt(key("other"), key("ip-c"))
	if wait := limiter.attempt(key("other"), key("ip-c")); wait == 0 {
		t.Fatal("a successful login reset the address")
	}
}

func TestLoginLimiterMemoryIsBounded(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	limiter := loginLimiter{now: func() time.Time { return now }, entries: map[loginLimiterKey]*loginLimiterEntry{}}
	for i := range loginLimiterMaxEntries {
		limiter.entries[loginAccountKey(strconv.Itoa(i))] = &loginLimiterEntry{failures: 1, last: now.Add(time.Duration(i) * time.Millisecond)}
	}
	now = now.Add(loginLimiterMaxEntries * time.Millisecond)
	for i := range 10 {
		limiter.attempt(loginAccountKey("new-"+strconv.Itoa(i)), loginAccountKey("ip"))
	}
	if len(limiter.entries) > loginLimiterMaxEntries {
		t.Fatalf("limiter holds %d entries", len(limiter.entries))
	}
	if limiter.entries[loginAccountKey("0")] != nil || limiter.entries[loginAccountKey(strconv.Itoa(loginLimiterMaxEntries-1))] == nil {
		t.Fatal("expected the oldest entries to be dropped first")
	}
	now = now.Add(loginLimiterMemory)
	limiter.attempt(loginAccountKey("later"), loginAccountKey("ip"))
	if len(limiter.entries) > 2 {
		t.Fatalf("expired entries were kept: %d", len(limiter.entries))
	}
}

func TestClientNetwork(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct{ remote, forwarded, want string }{
		"direct":                {"203.0.113.9:1234", "", "203.0.113.9"},
		"direct forged header":  {"203.0.113.9:1234", "1.2.3.4", "203.0.113.9"},
		"local proxy":           {"127.0.0.1:1234", "1.2.3.4, 203.0.113.9", "203.0.113.9"},
		"container proxy":       {"172.18.0.2:1234", "203.0.113.9", "203.0.113.9"},
		"proxy without header":  {"127.0.0.1:1234", "", "127.0.0.1"},
		"proxy with bad header": {"127.0.0.1:1234", "unknown", "127.0.0.1"},
		"ipv6 network":          {"[2001:db8:1:2:3:4:5:6]:1234", "", "2001:db8:1:2::/64"},
		"mapped ipv4":           {"[::ffff:203.0.113.9]:1234", "", "203.0.113.9"},
	} {
		req := loginRequest("", "", test.remote)
		if test.forwarded != "" {
			req.Header.Set("X-Forwarded-For", test.forwarded)
		}
		if got := clientNetwork(req); got != test.want {
			t.Errorf("%s: got %q, want %q", name, got, test.want)
		}
	}
}

func TestUnknownAccountsCostAsMuchAsRealOnes(t *testing.T) {
	t.Parallel()

	if cost, err := bcrypt.Cost([]byte(unknownAccountPasswordHash)); err != nil || cost != bcrypt.DefaultCost {
		t.Fatalf("dummy hash cost = %d, err = %v", cost, err)
	}
	_, login := loginTestServer(t)
	started := time.Now()
	res := login("nobody@example.com", "wrong", "203.0.113.1:1000")
	elapsed := time.Since(started)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "Invalid email or password.") {
		t.Fatalf("unexpected response %d", res.Code)
	}
	// A real check takes tens of milliseconds; answering at once would take one.
	if elapsed < 15*time.Millisecond {
		t.Fatalf("unknown account answered in %s without a password check", elapsed)
	}
}

func TestMQTTPasswordChecksAreCapped(t *testing.T) {
	t.Parallel()

	hash, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	slots := make(chan struct{}, 1)
	if !mqttPasswordMatches(context.Background(), slots, string(hash), "secret") || mqttPasswordMatches(context.Background(), slots, string(hash), "wrong") {
		t.Fatal("unexpected password result")
	}
	slots <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if mqttPasswordMatches(ctx, slots, string(hash), "secret") {
		t.Fatal("password checked without a free slot")
	}
	<-slots
	if !mqttPasswordMatches(context.Background(), slots, string(hash), "secret") {
		t.Fatal("slot was not released")
	}
}
