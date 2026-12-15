package wallpaper

import (
	"net/http"
	"strings"
)

// UserAgentTransport wraps an http.RoundTripper and applies a fallback User-Agent header
// when the caller/provider has not set an explicit User-Agent (e.g. Wikimedia's required policy UA).
type UserAgentTransport struct {
	http.RoundTripper
	UserAgent string
}

// RoundTrip executes a single HTTP transaction, preserving explicit provider User-Agent headers.
func (t *UserAgentTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clonedReq := req.Clone(req.Context())
	if strings.TrimSpace(clonedReq.Header.Get("User-Agent")) == "" {
		clonedReq.Header.Set("User-Agent", t.UserAgent)
	}
	return t.RoundTripper.RoundTrip(clonedReq)
}
