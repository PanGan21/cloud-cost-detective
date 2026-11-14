//go:build !fakecloud

package awsexport

// fakeEndpoint is empty in a release build, so the requests go only to AWS.
func fakeEndpoint() string { return "" }
