//go:build !fakecloud

package awscostapi

// fakeEndpoint is empty in a release build, so the requests go only to AWS.
func fakeEndpoint() string { return "" }
