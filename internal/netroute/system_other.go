//go:build !windows

package netroute

import (
	"net/http"
	"net/url"
)

// platformProxy has nothing to add off Windows: the environment is the only
// place a proxy is configured there.
func platformProxy(req *http.Request) (*url.URL, error) {
	return nil, nil
}

// platformProxyConfigured is false off Windows.
func platformProxyConfigured() bool {
	return false
}

// PACError exists on every platform so the Windows case is explained in the
// same words wherever the message is read.
type PACError struct {
	URL string
}

func (e *PACError) Error() string {
	return "the system proxy is a PAC script (" + e.URL + ")"
}
