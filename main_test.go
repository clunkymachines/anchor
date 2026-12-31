package main

import (
	"net/http"
	"testing"
)

func TestHTTPServerTimeouts(t *testing.T) {
	server := newHTTPServer(":0", http.NotFoundHandler())
	if server.ReadHeaderTimeout <= 0 || server.IdleTimeout <= 0 {
		t.Fatalf("idle connections must be closed: %+v", server)
	}
	// These would cut server-sent events, firmware downloads and large uploads.
	if server.WriteTimeout != 0 || server.ReadTimeout != 0 {
		t.Fatalf("global read or write timeouts must stay unset: %+v", server)
	}
}
