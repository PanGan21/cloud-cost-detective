package kubernetes

import (
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors/httpclient"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// cluster is the context of a kubeconfig that passed the checks of section 5.9.8.
type cluster struct {
	context string
	host    string // the host and the port of the cluster server
	base    string // the path of the cluster server with no slash at the end, or empty
	rest    *rest.Config
}

// loadCluster reads the kubeconfig and applies the checks 1 and 2 of section 5.9.8.
// Each error is a *domain.Error with the text and the fix of the check.
func loadCluster(c Config) (*cluster, error) {
	paths, err := kubeconfigPaths(c.Kubeconfig)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(paths, exists) {
		return nil, domain.Errorf(domain.KindInvalid, FixNoKubeconfig, "No kubeconfig at %s.", httpclient.Display(paths[0]))
	}
	rules := &clientcmd.ClientConfigLoadingRules{Precedence: paths}
	raw, err := rules.Load()
	if err != nil {
		// The error of the parser can quote the file, so the text does not include it.
		return nil, domain.Errorf(domain.KindInvalid, "Run kubectl config view to find the error.", "The kubeconfig is not valid.")
	}
	name, err := contextName(raw, c.Context)
	if err != nil {
		return nil, err
	}
	cl := raw.Clusters[raw.Contexts[name].Cluster]
	if cl == nil {
		return nil, domain.Errorf(domain.KindInvalid, "Run kubectl config view to find the error.", "The kubeconfig has no cluster for this context.")
	}
	server, err := checkCluster(cl)
	if err != nil {
		return nil, err
	}
	rc, err := clientcmd.NewNonInteractiveClientConfig(*raw, name, &clientcmd.ConfigOverrides{}, nil).ClientConfig()
	if err != nil {
		return nil, domain.Errorf(domain.KindInvalid, "Run kubectl config view to find the error.", "The kubeconfig is not valid.")
	}
	return &cluster{context: name, host: server.Host, base: strings.TrimSuffix(server.Path, "/"), rest: rc}, nil
}

// currentContext is the name of the current context of the kubeconfig, or empty when the tool cannot read it.
// It only reads the file. It runs no login command.
func currentContext(c Config) string {
	paths, err := kubeconfigPaths(c.Kubeconfig)
	if err != nil || !slices.ContainsFunc(paths, exists) {
		return ""
	}
	raw, err := (&clientcmd.ClientConfigLoadingRules{Precedence: paths}).Load()
	if err != nil {
		return ""
	}
	return raw.CurrentContext
}

// kubeconfigPaths gives the files to read: the field, else the files of $KUBECONFIG, else ~/.kube/config.
func kubeconfigPaths(field string) ([]string, error) {
	if field != "" {
		p, err := httpclient.ExpandHome(field)
		if err != nil {
			return nil, err
		}
		return []string{p}, nil
	}
	if env := filepath.SplitList(os.Getenv("KUBECONFIG")); len(env) > 0 {
		return env, nil
	}
	p, err := httpclient.ExpandHome("~/.kube/config")
	if err != nil {
		return nil, err
	}
	return []string{p}, nil
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return !errors.Is(err, fs.ErrNotExist)
}

func contextName(raw *clientcmdapi.Config, field string) (string, error) {
	names := make([]string, 0, len(raw.Contexts))
	for n := range raw.Contexts {
		names = append(names, n)
	}
	slices.Sort(names)
	if len(names) == 0 {
		return "", domain.Errorf(domain.KindInvalid, "Run kubectl config get-contexts to see the contexts.", "The kubeconfig has no contexts.")
	}
	fix := "Use one of these contexts: " + strings.Join(names, ", ") + "."
	name := field
	if name == "" {
		name = raw.CurrentContext
	}
	if name == "" {
		return "", domain.Errorf(domain.KindInvalid, fix, "The kubeconfig has no current context.")
	}
	if raw.Contexts[name] == nil {
		return "", domain.Errorf(domain.KindInvalid, fix, "The kubeconfig has no context with this name.")
	}
	return name, nil
}

// checkCluster rejects the settings that weaken the certificate check or send the requests to another host (section 10.1, item 11.10).
func checkCluster(cl *clientcmdapi.Cluster) (*url.URL, error) {
	if cl.InsecureSkipTLSVerify {
		return nil, domain.Errorf(domain.KindInvalid, "Add the CA of the cluster to the kubeconfig. Then remove insecure-skip-tls-verify.", "The kubeconfig skips the certificate check for this cluster.")
	}
	if cl.ProxyURL != "" {
		return nil, domain.Errorf(domain.KindInvalid, "Use a context with no proxy-url.", "The kubeconfig sends the requests through a proxy.")
	}
	u, err := url.Parse(cl.Server)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, domain.Errorf(domain.KindInvalid, "Run kubectl config view to find the error.", "The cluster address in the kubeconfig is not valid.")
	}
	if u.Scheme == "http" && !httpclient.IsLocal(u.Hostname()) {
		return nil, domain.Errorf(domain.KindInvalid, "Use the https address of the cluster.", "The cluster address uses http.")
	}
	return u, nil
}
