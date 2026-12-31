package fota

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"anchor/internal/domain"
)

const testExpiry = "2026-06-13T08:00:00Z"

func testTask() domain.DeviceTask {
	return domain.DeviceTask{ID: 7, Type: domain.TaskTypeFOTA, ParametersJSON: `{"release_id":9}`, ExpiresAt: testExpiry}
}

func TestSignedURL(t *testing.T) {
	t.Parallel()

	urls := New(" https://anchor.example.com/files/ ", []byte("0123456789abcdef0123456789abcdef"))
	raw, err := urls.ForTask(42, testTask())
	if err != nil {
		t.Fatalf("build URL: %v", err)
	}
	unsigned := "https://anchor.example.com/files/org/42/releases/9/binary"
	if !strings.HasPrefix(raw, unsigned+"?exp=1781337600&sig=") {
		t.Fatalf("unexpected URL %q", raw)
	}
	if extra := len(raw) - len(unsigned); extra > 50 {
		t.Fatalf("the signature adds %d characters, too many for small devices", extra)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	query := parsed.Query()
	expiry, _ := time.Parse(time.RFC3339, testExpiry)

	if !urls.Verify(42, 9, query, expiry) {
		t.Fatal("valid URL refused")
	}
	if urls.Verify(42, 9, query, expiry.Add(time.Second)) {
		t.Fatal("expired URL accepted")
	}
	if urls.Verify(43, 9, query, expiry) || urls.Verify(42, 10, query, expiry) {
		t.Fatal("the signature must only open its own release")
	}
	if New("", []byte("another key")).Verify(42, 9, query, expiry) {
		t.Fatal("URL signed with another key accepted")
	}
	for name, change := range map[string]func(url.Values){
		"later expiry":      func(q url.Values) { q.Set("exp", "1981337600") },
		"no expiry":         func(q url.Values) { q.Del("exp") },
		"no signature":      func(q url.Values) { q.Del("sig") },
		"empty signature":   func(q url.Values) { q.Set("sig", "") },
		"shorter signature": func(q url.Values) { q.Set("sig", q.Get("sig")[:4]) },
		"invalid signature": func(q url.Values) { q.Set("sig", "!") },
	} {
		changed := parsed.Query()
		change(changed)
		if urls.Verify(42, 9, changed, expiry) {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSignedURLNeedsAKeyAndAnExpiry(t *testing.T) {
	t.Parallel()

	var missing *URLs
	for name, urls := range map[string]*URLs{"nil": missing, "no key": New("https://anchor.example.com", nil)} {
		if _, err := urls.ForTask(42, testTask()); err == nil {
			t.Errorf("%s: built a URL", name)
		}
		if urls.Verify(42, 9, url.Values{"exp": {"9999999999"}, "sig": {""}}, time.Now()) {
			t.Errorf("%s: accepted a URL", name)
		}
	}
	task := testTask()
	task.ExpiresAt = ""
	if _, err := New("", []byte("key")).ForTask(42, task); err == nil {
		t.Error("built a URL that never expires")
	}
}
