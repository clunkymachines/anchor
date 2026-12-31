package web

import "net/http"

// mqttCallbackMaxBytes leaves plenty of room for the longest MQTT topic, which
// is 64 KiB before encoding.
const mqttCallbackMaxBytes = 256 << 10

// protectHTTP refuses requests that change something when another site sends
// them, and sets the security headers of every response. Requests without
// browser headers, such as those of devices and the broker, are not affected.
// The ResponseWriter is passed through unchanged: event streams need to flush.
func protectHTTP(next http.Handler) http.Handler {
	protected := http.NewCrossOriginProtection().Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("X-Content-Type-Options", "nosniff")
		// Invitation tokens are part of URLs.
		header.Set("Referrer-Policy", "same-origin")
		header.Set("Content-Security-Policy", "frame-ancestors 'none'")
		protected.ServeHTTP(w, r)
	})
}

func limitMQTTCallbackBody(next http.HandlerFunc) http.Handler {
	return http.MaxBytesHandler(next, mqttCallbackMaxBytes)
}
