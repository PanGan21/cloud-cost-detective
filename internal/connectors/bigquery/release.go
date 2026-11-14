//go:build !fakecloud

package bigquery

import "net/http"

// networkTransport is the network transport of a release build: the requests go only to Google.
func networkTransport() http.RoundTripper { return baseTransport() }
