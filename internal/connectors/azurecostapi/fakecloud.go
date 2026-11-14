//go:build fakecloud

package azurecostapi

import (
	"net/url"
	"os"
)

// fakeEndpoint is the address of the fake cloud of the UI tests (section 10.4, item 11). Only a build with the tag
// fakecloud reads it. ok is false when CCD_FAKE_CLOUD_URL is empty or not valid.
func fakeEndpoint() (url.URL, bool) {
	u, err := url.Parse(os.Getenv("CCD_FAKE_CLOUD_URL"))
	if err != nil || u.Host == "" {
		return url.URL{}, false
	}
	return url.URL{Scheme: u.Scheme, Host: u.Host}, true
}
