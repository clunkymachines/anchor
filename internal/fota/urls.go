// Package fota builds and checks the signed URLs devices use to download
// firmware.
package fota

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"anchor/internal/domain"
)

const (
	expiryParameter    = "exp"
	signatureParameter = "sig"

	// signatureSize is 128 bits: impossible to guess, and short enough for the
	// URL buffers of small devices.
	signatureSize = 16
)

// URLs builds the firmware URL sent with a task and verifies it when the device
// comes back. Every transport must use it, so that they all send the same URL.
type URLs struct {
	baseURL string
	key     []byte
}

// New returns a builder for URLs that start with baseURL, which can be empty to
// send relative URLs, and are signed with key.
func New(baseURL string, key []byte) *URLs {
	return &URLs{baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"), key: key}
}

// BaseURL returns the configured base without a trailing slash.
func (u *URLs) BaseURL() string {
	if u == nil {
		return ""
	}
	return u.baseURL
}

// ForTask returns the URL of the firmware a FOTA task installs. It works until
// the task expires.
func (u *URLs) ForTask(organisationID int64, task domain.DeviceTask) (string, error) {
	if u == nil || len(u.key) == 0 {
		return "", errors.New("firmware URL signing is not configured")
	}
	params, err := domain.ParseFOTATaskParameters(task.ParametersJSON)
	if err != nil {
		return "", err
	}
	expiresAt, err := domain.ParseTaskTime(task.ExpiresAt)
	if err != nil {
		return "", err
	}
	expiry := expiresAt.Unix()
	return u.baseURL + "/org/" + strconv.FormatInt(organisationID, 10) + "/releases/" + strconv.FormatInt(params.ReleaseID, 10) + "/binary" +
		"?" + expiryParameter + "=" + strconv.FormatInt(expiry, 10) +
		"&" + signatureParameter + "=" + base64.RawURLEncoding.EncodeToString(u.signature(organisationID, params.ReleaseID, expiry)), nil
}

// IsSigned reports whether query carries a signature, valid or not.
func IsSigned(query url.Values) bool {
	return query.Has(expiryParameter) || query.Has(signatureParameter)
}

// Verify reports whether query holds a valid signature for this release that has
// not expired.
func (u *URLs) Verify(organisationID, releaseID int64, query url.Values, now time.Time) bool {
	if u == nil || len(u.key) == 0 {
		return false
	}
	expiry, err := strconv.ParseInt(query.Get(expiryParameter), 10, 64)
	if err != nil {
		return false
	}
	signature, err := base64.RawURLEncoding.DecodeString(query.Get(signatureParameter))
	if err != nil {
		return false
	}
	return hmac.Equal(signature, u.signature(organisationID, releaseID, expiry)) && now.Unix() <= expiry
}

func (u *URLs) signature(organisationID, releaseID, expiry int64) []byte {
	mac := hmac.New(sha256.New, u.key)
	mac.Write([]byte("release-binary:" + strconv.FormatInt(organisationID, 10) + ":" + strconv.FormatInt(releaseID, 10) + ":" + strconv.FormatInt(expiry, 10)))
	return mac.Sum(nil)[:signatureSize]
}
