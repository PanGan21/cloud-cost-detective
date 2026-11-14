//go:build fakecloud

package awscostapi

import "os"

// fakeEndpoint is the address of the fake cloud of the UI tests (section 10.4, item 11). Only a build with the tag
// fakecloud reads it.
func fakeEndpoint() string { return os.Getenv("CCD_FAKE_CLOUD_URL") }
