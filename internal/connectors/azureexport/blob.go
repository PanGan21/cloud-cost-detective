package azureexport

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/azurecli"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/retry"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// apiVersion is the value of the header x-ms-version of each request.
const apiVersion = "2023-11-03"

// pageSize is the largest page of List Blobs.
const pageSize = 5000

// stallTimeout is the time limit for the first byte and for each pause of a data file (section 5.12.3).
const stallTimeout = 30 * time.Second

// errChanged is the error of a month that Azure changed during the read: a data file has another size or is gone.
var errChanged = errors.New("the export changed during the read")

// blob is one item of List Blobs.
type blob struct {
	Name         string
	Size         int64
	ETag         string
	LastModified time.Time
}

// client sends the two GET operations of the connector to one container.
type client struct {
	base       url.URL // the scheme and the host of the storage account
	cfg        Config
	sas        string           // the SAS token with no "?" at the start, empty with azure_cli
	tokens     *azurecli.Source // nil with sas
	lists      *http.Client     // for lists and manifests: whole bodies of at most 100 MB, with retries
	files      *http.Client     // for data files: streams
	fileWaits  []time.Duration  // the waits before the second and the third try of a data file
	stall      time.Duration
	online     func(ctx context.Context) bool
	connection string
}

// statusError is the answer of Azure with a status that is not 2xx.
type statusError struct {
	code    int
	errCode string // the header x-ms-error-code
}

func (e *statusError) Error() string { return fmt.Sprintf("Azure answered with the status %d", e.code) }

// do sends one GET request to the path with the query, and adds the sign-in.
func (c *client) do(ctx context.Context, hc *http.Client, p string, q url.Values) (*http.Response, error) {
	u := c.base
	u.Path = p
	u.RawQuery = q.Encode()
	if c.sas != "" {
		if u.RawQuery != "" {
			u.RawQuery += "&"
		}
		u.RawQuery += c.sas
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		// The error of the request has the URL with the SAS token, so the text does not show it.
		return nil, domain.Errorf(domain.KindInvalid, "Check the fields of the connection.", "The address of the container is not valid.")
	}
	req.Header.Set("x-ms-version", apiVersion)
	if c.tokens != nil {
		token, err := c.tokens.Token(ctx)
		if err != nil {
			return nil, cliError(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
		res.Body.Close()
		return nil, &statusError{code: res.StatusCode, errCode: res.Header.Get("x-ms-error-code")}
	}
	return res, nil
}

// listing is the XML answer of List Blobs.
type listing struct {
	Blobs []struct {
		Name       string `xml:"Name"`
		Properties struct {
			LastModified  string `xml:"Last-Modified"`
			ETag          string `xml:"Etag"`
			ContentLength int64  `xml:"Content-Length"`
		} `xml:"Properties"`
	} `xml:"Blobs>Blob"`
	NextMarker string `xml:"NextMarker"`
}

// list returns the blobs whose names start with prefix. max is the size of one page. With all, list reads all pages.
func (c *client) list(ctx context.Context, prefix string, max int, all bool) ([]blob, error) {
	var out []blob
	marker := ""
	for {
		q := url.Values{"restype": {"container"}, "comp": {"list"}, "prefix": {prefix}, "maxresults": {strconv.Itoa(max)}}
		if marker != "" {
			q.Set("marker", marker)
		}
		res, err := c.do(ctx, c.lists, "/"+c.cfg.Container, q)
		if err != nil {
			return nil, c.failure(ctx, err)
		}
		var l listing
		err = xml.NewDecoder(res.Body).Decode(&l)
		res.Body.Close()
		if err != nil {
			return nil, errNotBlobList
		}
		for _, b := range l.Blobs {
			modified, err := http.ParseTime(b.Properties.LastModified)
			if err != nil {
				return nil, errNotBlobList
			}
			out = append(out, blob{Name: b.Name, Size: b.Properties.ContentLength, ETag: b.Properties.ETag, LastModified: modified})
		}
		if l.NextMarker == "" || !all {
			return out, nil
		}
		marker = l.NextMarker
	}
}

var errNotBlobList = domain.Errorf(domain.KindUpstream, "Check the name of the storage account. If the problem stays, report it.", "The answer is not a list of blobs of Azure Storage.")

// read returns the body of a small blob, for example a manifest.
func (c *client) read(ctx context.Context, name string) ([]byte, error) {
	res, err := c.do(ctx, c.lists, "/"+c.cfg.Container+"/"+name, nil)
	if err != nil {
		return nil, c.failure(ctx, err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, c.failure(ctx, err)
	}
	return b, nil
}

// download writes a data file to dst. A retry starts the file again.
func (c *client) download(ctx context.Context, b blob, dst string) error {
	for try := 0; ; try++ {
		err := c.downloadOnce(ctx, b, dst)
		if err == nil || ctx.Err() != nil || !retryable(err) || try >= len(c.fileWaits) {
			if err != nil && !errors.Is(err, errChanged) {
				return c.failure(ctx, err)
			}
			return err
		}
		t := time.NewTimer(c.fileWaits[try])
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}

// errStalled is the error of a data file with no byte for the stall time.
var errStalled = errors.New("the data file stalled")

func (c *client) downloadOnce(ctx context.Context, b blob, dst string) error {
	fctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var stalled atomic.Bool
	timer := time.AfterFunc(c.stall, func() { stalled.Store(true); cancel() })
	defer timer.Stop()
	res, err := c.do(fctx, c.files, "/"+c.cfg.Container+"/"+b.Name, nil)
	if err != nil {
		if stalled.Load() {
			return errStalled
		}
		var s *statusError
		if errors.As(err, &s) && s.code == http.StatusNotFound {
			return errChanged
		}
		return err
	}
	defer res.Body.Close()
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("make the file of the fetch: %w", err)
	}
	r := &idleReader{r: io.LimitReader(res.Body, b.Size+1), timer: timer, stall: c.stall}
	n, copyErr := io.Copy(f, r)
	closeErr := f.Close()
	switch {
	case stalled.Load():
		return errStalled
	case copyErr != nil:
		return copyErr
	case closeErr != nil:
		return fmt.Errorf("write the file of the fetch: %w", closeErr)
	case n != b.Size:
		return errChanged
	}
	return nil
}

// idleReader starts the stall timer again after each read.
type idleReader struct {
	r     io.Reader
	timer *time.Timer
	stall time.Duration
}

func (r *idleReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.timer.Reset(r.stall)
	}
	return n, err
}

// retryable reports a network error or the status 429, 500, 502, 503, or 504.
func retryable(err error) bool {
	var s *statusError
	if errors.As(err, &s) {
		return s.code == http.StatusTooManyRequests || s.code >= 500
	}
	var local *fs.PathError
	var d *domain.Error
	return !errors.Is(err, connectors.ErrBlocked) && !errors.Is(err, errStalled) && !retry.CertificateError(err) && !isNoHost(err) &&
		!errors.As(err, &local) && !errors.As(err, &d)
}

// dnsWorks reports whether the DNS resolves management.azure.com. With no network, the DNS of macOS also says that
// the host of the storage account does not exist. Then the text must name the network, not the storage account.
func dnsWorks(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := net.DefaultResolver.LookupHost(ctx, "management.azure.com")
	return err == nil
}

func isNoHost(err error) bool {
	var dns *net.DNSError
	return errors.As(err, &dns) && dns.IsNotFound
}

// failure changes an error into a text for the user. The text never has the URL, because the URL can hold the SAS token.
func (c *client) failure(ctx context.Context, err error) error {
	host := c.base.Host
	var s *statusError
	var d *domain.Error
	var local *fs.PathError
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, &d) && connectors.IsTransient(err):
		return connectors.Transient(d)
	case errors.As(err, &d):
		return d
	case errors.As(err, &local):
		// An error of a local file of the fetch, not of Azure.
		return err
	case errors.As(err, &s):
		return c.statusFailure(s)
	case errors.Is(err, connectors.ErrBlocked):
		return connectors.BlockedError(name)
	case isNoHost(err) && c.online(ctx):
		return domain.Errorf(domain.KindUpstream, "Check the name of the storage account.", "The storage account %s does not exist.", c.cfg.Account)
	case errors.Is(err, retry.ErrRedirect):
		return domain.Errorf(domain.KindUpstream, "Check the name of the storage account.", "Azure sent a redirect to another address.")
	case errors.Is(err, retry.ErrTooLarge):
		return domain.Errorf(domain.KindUpstream, "Report this problem.", "Azure sent more than 100 MB in one answer.")
	case retry.CertificateError(err):
		return domain.Errorf(domain.KindUpstream, "Check the network of this computer. A proxy or a firewall can change the certificate.", "The certificate of %s is not trusted.", c.base.Hostname())
	case errors.Is(err, retry.ErrTimeout), errors.Is(err, errStalled):
		return connectors.Transient(domain.Errorf(domain.KindUpstream, "Try again later.", "%s did not answer in 30 seconds.", host))
	}
	return connectors.Transient(domain.Errorf(domain.KindUpstream, "Check the network of this computer. Then test again.", "Nothing answers at %s.", host))
}

func (c *client) statusFailure(s *statusError) error {
	switch {
	case s.code == http.StatusForbidden || s.code == http.StatusUnauthorized:
		fix := FixRole
		if c.tokens == nil {
			fix = "Make a SAS token for this container with the permissions Read and List."
		}
		return domain.Errorf(domain.KindUpstream, fix, "Azure refused the list of the container %s (%d).", c.cfg.Container, s.code)
	case s.code == http.StatusNotFound && s.errCode == "ContainerNotFound":
		return domain.Errorf(domain.KindUpstream, "Check the name of the container.", "The container %s does not exist in %s.", c.cfg.Container, c.cfg.Account)
	case s.code >= 500 || s.code == http.StatusTooManyRequests:
		return connectors.Transient(domain.Errorf(domain.KindUpstream, "Try again later.", "Azure had an error (%d).", s.code))
	}
	return domain.Errorf(domain.KindUpstream, "Report this problem.", "Azure rejected the request (%d).", s.code)
}

// cliError is the error of the Azure CLI sign-in (section 5.12.6, test step 2).
func cliError(err error) error {
	switch {
	case errors.Is(err, azurecli.ErrNotInstalled):
		return domain.Errorf(domain.KindUpstream, "Add the folder of az to PATH in the cron job, or use a SAS token.", "The tool cannot find the az command in PATH.")
	case errors.Is(err, azurecli.ErrNoToken):
		return domain.Errorf(domain.KindUpstream, "Run az login. Then test again.", "The Azure CLI did not give a token.")
	}
	return err
}

// FixRole is the fix of a refused list with the Azure CLI sign-in. The CLI changes it into a command (section 9).
const FixRole = "Give your account the role Storage Blob Data Reader on the container. Select Show the policy, then give the role."
