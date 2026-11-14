//go:build !fakecloud

package azureexport

import "net/url"

// fakeEndpoint gives no address in a release build, so the requests go only to Azure.
func fakeEndpoint() (url.URL, bool) { return url.URL{}, false }
