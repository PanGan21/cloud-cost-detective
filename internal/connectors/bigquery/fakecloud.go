//go:build fakecloud

package bigquery

import (
	"net/http"
	"net/url"
	"os"
)

// networkTransport sends each request that passed the guards to the fake cloud of the UI tests (section 10.4, item 11).
// Only a build with the tag fakecloud reads CCD_FAKE_CLOUD_URL.
func networkTransport() http.RoundTripper {
	to, err := url.Parse(os.Getenv("CCD_FAKE_CLOUD_URL"))
	if err != nil || to.Host == "" {
		return baseTransport()
	}
	return fakeCloud{to: to, next: baseTransport()}
}

type fakeCloud struct {
	to   *url.URL
	next http.RoundTripper
}

func (f fakeCloud) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host, req.Host = f.to.Scheme, f.to.Host, ""
	return f.next.RoundTrip(req)
}
