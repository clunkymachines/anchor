package web

import (
	"errors"
	"net/http"
	"regexp"
)

const minMQTTCallbackSecretLength = 24

var mqttCallbackSecretPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// ValidateMQTTCallbackSecret checks a secret that is carried in the callback
// path. An empty secret is valid and leaves the callbacks open.
func ValidateMQTTCallbackSecret(secret string) error {
	if secret == "" {
		return nil
	}
	if len(secret) < minMQTTCallbackSecretLength {
		return errors.New("the MQTT callback secret must have at least 24 characters")
	}
	if !mqttCallbackSecretPattern.MatchString(secret) {
		return errors.New("the MQTT callback secret can only contain letters, digits, - and _")
	}
	return nil
}

// registerMQTTCallbacks serves the broker callbacks. mosquitto-go-auth cannot
// send a header but its paths are configurable, so the secret is in the path.
// The open paths do not exist when a secret is set.
func (s *Server) registerMQTTCallbacks(mux *http.ServeMux) {
	callbacks := map[string]http.HandlerFunc{
		"auth":      s.mqttAuth,
		"superuser": s.mqttSuperuser,
		"acl":       s.mqttACL,
	}
	if s.mqttCallbackSecret == "" {
		s.log().Warn("MQTT callbacks accept requests from anyone who can reach Anchor; set ANCHOR_MQTT_CALLBACK_SECRET to restrict them to the broker")
	}
	for name, callback := range callbacks {
		if s.mqttCallbackSecret == "" {
			mux.Handle("POST /mqtt/"+name, limitMQTTCallbackBody(callback))
			continue
		}
		mux.Handle("POST /mqtt/{secret}/"+name, limitMQTTCallbackBody(func(w http.ResponseWriter, r *http.Request) {
			if !constantTimeTokenEqual(r.PathValue("secret"), s.mqttCallbackSecret) {
				http.NotFound(w, r)
				return
			}
			callback(w, r)
		}))
	}
}

// mqttCallbackPrefix is shown in the integration page. It never contains the
// secret itself.
func (s *Server) mqttCallbackPrefix() string {
	if s.mqttCallbackSecret == "" {
		return "/mqtt"
	}
	return "/mqtt/{secret}"
}
