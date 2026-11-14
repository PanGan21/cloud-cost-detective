package fakes

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/xml"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

//go:embed testdata/azure
var azureData embed.FS

// Values of the fake Azure Blob storage.
const (
	AzureAccount   = "ccdbilling"
	AzureContainer = "exports"
	// AzureToken is the bearer token of the fake az command, the fake storage, and the fake Cost Management.
	AzureToken = "fake-azure-token"
	// AzureSAS is a container SAS token with only Read and List that expires in 2027. Its signature is a test value.
	AzureSAS = "sv=2023-11-03&sr=c&sp=rl&se=2027-01-31T00%3A00%3A00Z&spr=https&skoid=00000000-0000-0000-0000-000000000009&sig=dGVzdC1zaWduYXR1cmU%3D"
	// AzureBlobVersion is the x-ms-version that the fake requires.
	AzureBlobVersion = "2023-11-03"
)

// AzureBlobModified is the Last-Modified of each golden blob.
var AzureBlobModified = time.Date(2026, 11, 13, 6, 30, 0, 0, time.UTC)

type azureBlob struct {
	data     []byte
	version  int
	etag     string
	modified time.Time
}

// AzureBlob is a fake Azure Blob storage account (section 10.4, item 14). It answers List Blobs (XML, with
// NextMarker) and Get Blob for the container AzureContainer, and records each request. Each request must have
// x-ms-version 2023-11-03, and the SAS token AzureSAS or the bearer token AzureToken. The golden blobs are in
// testdata/azure/blobs. The export billing/focus-daily is an MCA export: September from Export selected dates,
// October with two runs, a manifest of another type, and a date folder with part of a month, and November. The
// export billing/focus-ea has the BillingAccountId form of an EA. billing/focus-late has an MCA month with a late
// charge of the next billing period. billing/focus-sub has the scope of a subscription. billing/actual-only has
// only a manifest of another type.
type AzureBlob struct {
	Server *httptest.Server

	mu       sync.Mutex
	blobs    map[string]*azureBlob
	requests []HTTPRequest
	script   script
	errCode  string
	pageSize int
	// afterGet runs after the answer of each Get Blob, without the lock.
	afterGet func(name string)
}

// NewAzureBlob starts the fake storage. The test stops it at its end.
func NewAzureBlob(t testing.TB) *AzureBlob {
	a := &AzureBlob{blobs: map[string]*azureBlob{}}
	root := "testdata/azure/blobs"
	err := fs.WalkDir(azureData, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := azureData.ReadFile(p)
		if err != nil {
			return err
		}
		a.blobs[strings.TrimPrefix(p, root+"/")] = &azureBlob{data: b, etag: etag(b, 0), modified: AzureBlobModified}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Server = httptest.NewServer(http.HandlerFunc(a.serve))
	t.Cleanup(a.Server.Close)
	return a
}

func etag(b []byte, version int) string {
	sum := sha256.Sum256(append(b, byte(version)))
	return `"0x8DE` + strings.ToUpper(hex.EncodeToString(sum[:6])) + `"`
}

// URL is the scheme and the host of the fake, for the endpoint of the connector.
func (a *AzureBlob) URL() url.URL {
	u, _ := url.Parse(a.Server.URL)
	return url.URL{Scheme: u.Scheme, Host: u.Host}
}

// Put adds or replaces a blob. It gets a new ETag and the Last-Modified time.
func (a *AzureBlob) Put(name string, data []byte, modified time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	version := 0
	if old, ok := a.blobs[name]; ok {
		version = old.version + 1
	}
	a.blobs[name] = &azureBlob{data: data, version: version, etag: etag(data, version), modified: modified}
}

// Touch gives a blob a new ETag with the same bytes.
func (a *AzureBlob) Touch(name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	b := a.blobs[name]
	b.version++
	b.etag = etag(b.data, b.version)
}

// Remove deletes a blob.
func (a *AzureBlob) Remove(name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.blobs, name)
}

// Blob returns the bytes of a blob.
func (a *AzureBlob) Blob(name string) []byte {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.blobs[name].data
}

// Names returns the names of the blobs that start with prefix, sorted.
func (a *AzureBlob) Names(prefix string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for n := range a.blobs {
		if strings.HasPrefix(n, prefix) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// SetStatus makes each answer have the status and the error code, for example 403 and AuthorizationPermissionMismatch.
// 0 gives the normal answers again.
func (a *AzureBlob) SetStatus(code int, errCode string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.script.status, a.errCode = code, errCode
}

// FailNext makes the next answers have these statuses, for example 503 before a 200.
func (a *AzureBlob) FailNext(codes ...int) { a.mu.Lock(); a.script.failures = codes; a.mu.Unlock() }

// SetDelay makes each answer wait, to give a slow answer.
func (a *AzureBlob) SetDelay(d time.Duration) { a.mu.Lock(); a.script.delay = d; a.mu.Unlock() }

// SetPageSize makes List Blobs give at most n blobs in a page, so that the client must use NextMarker.
func (a *AzureBlob) SetPageSize(n int) { a.mu.Lock(); a.pageSize = n; a.mu.Unlock() }

// AfterGet runs f after each answer of Get Blob, for example to change a manifest during the read.
func (a *AzureBlob) AfterGet(f func(name string)) { a.mu.Lock(); a.afterGet = f; a.mu.Unlock() }

// Requests returns the recorded requests.
func (a *AzureBlob) Requests() []HTTPRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]HTTPRequest(nil), a.requests...)
}

// Operations returns the operations of the recorded requests in the form of AllowedOperations of the connector.
func (a *AzureBlob) Operations() map[string]bool {
	out := map[string]bool{}
	for _, r := range a.Requests() {
		if r.Path == "/"+AzureContainer {
			out[r.Method+" /<container>?restype=container&comp=list"] = true
		} else {
			out[r.Method+" /<container>/<export path><blob>"] = true
		}
	}
	return out
}

func (a *AzureBlob) serve(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	a.requests = append(a.requests, record(r))
	code, delay := a.script.next()
	errCode := a.errCode
	a.mu.Unlock()
	if !wait(r, delay) {
		return
	}
	if code != 0 && code != http.StatusOK {
		azureError(w, code, errCode)
		return
	}
	if r.Header.Get("x-ms-version") != AzureBlobVersion {
		azureError(w, http.StatusBadRequest, "MissingRequiredHeader")
		return
	}
	if !authorized(r) {
		azureError(w, http.StatusForbidden, "AuthenticationFailed")
		return
	}
	if r.Method != http.MethodGet {
		azureError(w, http.StatusMethodNotAllowed, "UnsupportedHttpVerb")
		return
	}
	container, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if container != AzureContainer {
		azureError(w, http.StatusNotFound, "ContainerNotFound")
		return
	}
	q := r.URL.Query()
	if name == "" {
		if q.Get("restype") != "container" || q.Get("comp") != "list" {
			azureError(w, http.StatusBadRequest, "InvalidQueryParameterValue")
			return
		}
		a.list(w, q)
		return
	}
	a.get(w, name)
}

// authorized checks the SAS token or the bearer token.
func authorized(r *http.Request) bool {
	if h := r.Header.Get("Authorization"); h != "" {
		return h == "Bearer "+AzureToken
	}
	want, _ := url.ParseQuery(AzureSAS)
	got := r.URL.Query()
	for k := range want {
		if got.Get(k) != want.Get(k) {
			return false
		}
	}
	return true
}

func azureError(w http.ResponseWriter, code int, errCode string) {
	if errCode != "" {
		w.Header().Set("x-ms-error-code", errCode)
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?><Error><Code>` + errCode + `</Code><Message>scripted error</Message></Error>`))
}

type xmlBlob struct {
	Name       string `xml:"Name"`
	Properties struct {
		LastModified  string `xml:"Last-Modified"`
		ETag          string `xml:"Etag"`
		ContentLength int    `xml:"Content-Length"`
		BlobType      string `xml:"BlobType"`
	} `xml:"Properties"`
}

type xmlList struct {
	XMLName       xml.Name  `xml:"EnumerationResults"`
	ContainerName string    `xml:"ContainerName,attr"`
	Prefix        string    `xml:"Prefix"`
	Marker        string    `xml:"Marker"`
	MaxResults    int       `xml:"MaxResults"`
	Blobs         []xmlBlob `xml:"Blobs>Blob"`
	NextMarker    string    `xml:"NextMarker"`
}

func (a *AzureBlob) list(w http.ResponseWriter, q url.Values) {
	prefix, marker := q.Get("prefix"), q.Get("marker")
	limit := 5000
	if n, err := strconv.Atoi(q.Get("maxresults")); err == nil && n > 0 && n < limit {
		limit = n
	}
	a.mu.Lock()
	if a.pageSize > 0 && a.pageSize < limit {
		limit = a.pageSize
	}
	var names []string
	for n := range a.blobs {
		if strings.HasPrefix(n, prefix) && n > marker {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	out := xmlList{ContainerName: AzureContainer, Prefix: prefix, Marker: marker, MaxResults: limit}
	for i, n := range names {
		if i == limit {
			out.NextMarker = names[i-1]
			break
		}
		b := a.blobs[n]
		x := xmlBlob{Name: n}
		x.Properties.LastModified = b.modified.UTC().Format(http.TimeFormat)
		x.Properties.ETag = b.etag
		x.Properties.ContentLength = len(b.data)
		x.Properties.BlobType = "BlockBlob"
		out.Blobs = append(out.Blobs, x)
	}
	a.mu.Unlock()
	w.Header().Set("Content-Type", "application/xml")
	_, _ = w.Write([]byte(xml.Header))
	_ = xml.NewEncoder(w).Encode(out)
}

func (a *AzureBlob) get(w http.ResponseWriter, name string) {
	a.mu.Lock()
	b, ok := a.blobs[name]
	after := a.afterGet
	a.mu.Unlock()
	if !ok {
		azureError(w, http.StatusNotFound, "BlobNotFound")
		return
	}
	w.Header().Set("ETag", b.etag)
	w.Header().Set("Last-Modified", b.modified.UTC().Format(http.TimeFormat))
	w.Header().Set("Content-Length", strconv.Itoa(len(b.data)))
	_, _ = w.Write(b.data)
	if after != nil {
		after(name)
	}
}

// AzureCLI puts a fake az command first in PATH for the test. The command prints the golden token of
// testdata/azure/token.json with the bearer token AzureToken, and records its arguments. With fail, it prints an
// error that holds a secret to standard error and exits with 1. It returns the file of the recorded arguments.
func AzureCLI(t testing.TB, fail bool, expires time.Time) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake az command is a shell script")
	}
	dir := t.TempDir()
	golden, err := azureData.ReadFile("testdata/azure/token.json")
	if err != nil {
		t.Fatal(err)
	}
	token := strings.NewReplacer(
		"EXPIRES_ON", strconv.FormatInt(expires.Unix(), 10),
		"EXPIRES_LOCAL", expires.Local().Format("2006-01-02 15:04:05.000000"),
	).Replace(string(golden))
	if err := os.WriteFile(filepath.Join(dir, "token.json"), []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(dir, "calls.txt")
	script := "#!/bin/sh\necho \"$@\" >> '" + calls + "'\n"
	if fail {
		script += "echo 'ERROR: AADSTS70043 refresh token secret-refresh-value expired. Run az login.' >&2\nexit 1\n"
	} else {
		script += "cat '" + filepath.Join(dir, "token.json") + "'\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "az"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return calls
}

// NoAzureCLI makes PATH hold no az command for the test.
func NoAzureCLI(t testing.TB) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
}
