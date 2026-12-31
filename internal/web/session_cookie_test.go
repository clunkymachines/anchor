package web

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSessionCookieIsSecureOverHTTPS(t *testing.T) {
	t.Parallel()

	server, _ := loginTestServer(t)
	for name, test := range map[string]struct {
		change func(*http.Request)
		want   bool
	}{
		"plain http":       {func(*http.Request) {}, false},
		"direct tls":       {func(r *http.Request) { r.TLS = &tls.ConnectionState{} }, true},
		"https proxy":      {func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") }, true},
		"chained proxies":  {func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "HTTPS, http") }, true},
		"plain http proxy": {func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "http") }, false},
	} {
		for action, handler := range map[string]http.HandlerFunc{"login": server.loginPost, "logout": server.logout} {
			req := loginRequest("user@example.com", "right-password", "203.0.113.1:1000")
			test.change(req)
			res := httptest.NewRecorder()
			handler(res, req)
			cookies := res.Result().Cookies()
			if len(cookies) != 1 || cookies[0].Name != sessionCookieName {
				t.Fatalf("%s, %s: expected the session cookie, got %#v (status %d)", name, action, cookies, res.Code)
			}
			if cookies[0].Secure != test.want || !cookies[0].HttpOnly {
				t.Errorf("%s, %s: Secure = %v, want %v", name, action, cookies[0].Secure, test.want)
			}
		}
	}
}
