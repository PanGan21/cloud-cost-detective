package ai

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The errors of the AI provider are plain words. The raw error stays for the AI log.
func TestProviderErrorsArePlain(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := ln.Addr().String()
	_ = ln.Close()
	tlsServer := httptest.NewTLSServer(http.NotFoundHandler())
	defer tlsServer.Close()
	cases := []struct {
		endpoint, detail, fix string
	}{
		{"http://" + closed + "/v1", "Nothing answers at " + closed + ".", "Start the AI provider, or check the address."},
		{"https://ai.example.invalid/v1", "The name ai.example.invalid is not known.", "Check the address."},
		{tlsServer.URL + "/v1", "The certificate of " + strings.TrimPrefix(tlsServer.URL, "https://") + " is not valid.", ""},
	}
	for _, c := range cases {
		set := DefaultSettings()
		set.Endpoint, set.Model, set.RequestTimeoutSeconds = c.endpoint, "m", 10
		p, err := newProvider(set, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = p.chat(context.Background(), chatRequest{Messages: []message{{Role: "user", Content: "x"}}})
		var pe *providerError
		if !errors.As(err, &pe) || pe.Detail != c.detail || (c.fix != "" && pe.Fix != c.fix) || pe.Raw == "" {
			t.Errorf("%s: got %+v", c.endpoint, pe)
		}
	}
}
