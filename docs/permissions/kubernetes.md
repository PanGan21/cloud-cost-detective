# Kubernetes connector: minimum access

The Kubernetes connector reads the nodes and the persistent volumes of one cluster. It uses only read access. It sends only these requests:

| Request | Use |
|---|---|
| `GET <base>/version` | The version of the cluster, for the test |
| `GET <base>/api/v1/nodes` | The list of nodes, in pages of 500 |
| `GET <base>/api/v1/persistentvolumes` | The list of persistent volumes, in pages of 500 |

`<base>` is the path of the cluster server in the kubeconfig, for example `/k8s/clusters/c-1`. It is empty for a server with no path.

A guard in the tool blocks each other request before it leaves the computer. The guard also blocks each request with the parameter `watch`.

## The role

The file [kubernetes.yaml](kubernetes.yaml) has two objects:

- A `ClusterRole` named `ccd-reader`. It permits only the verb `list` on `nodes` and `persistentvolumes`.
- A `ClusterRoleBinding` that gives this role to the group `ccd-readers`.

Apply the file with a user that can make cluster roles:

```text
kubectl apply -f kubernetes.yaml
```

The role has no rule for `GET /version`. Kubernetes permits this request for each user by default, with the role `system:public-info-viewer`.

## Why the role permits so little

- **No `get`.** The tool reads all objects of a type with one `list` request for each page. It never reads one object by its name.
- **No `watch`.** The tool reads the state at the time of a fetch. It does not keep a connection open to receive changes.
- **No `pods`.** Requests and use of pods need history. The Kubernetes API keeps no history, so this data comes from OpenCost.
- **No `secrets`.** The tool never needs a secret of the cluster. A role that can read secrets can read the credentials of other users and services.

## Add a user to the group

Kubernetes gets the groups of a user from the sign-in method of the cluster. Use the method of your cluster:

- **Client certificate.** The organization (`O`) of the certificate is the group. Make the key and the certificate request with the group `ccd-readers`:

  ```text
  openssl req -new -newkey rsa:2048 -nodes -keyout ccd.key -out ccd.csr -subj "/CN=ccd/O=ccd-readers"
  ```

  Send the request as a `CertificateSigningRequest` with the signer `kubernetes.io/kube-apiserver-client`. Then approve it with `kubectl certificate approve` and read the certificate from its status.
- **Amazon EKS.** Make an access entry for the IAM role of the user, with the Kubernetes group `ccd-readers`:

  ```text
  aws eks create-access-entry --cluster-name prod-eks --principal-arn arn:aws:iam::111122223333:role/ccd-reader --kubernetes-groups ccd-readers
  ```

- **OIDC.** Add the user to the group `ccd-readers` in your identity provider. The groups claim of the token must contain this group.

## Make a kubeconfig for the user

Give the tool a kubeconfig with one context for this user. Do not use the kubeconfig of an administrator.

For a client certificate:

```text
kubectl config set-cluster prod --server=https://cluster.example.com --certificate-authority=ca.crt --embed-certs --kubeconfig=ccd.kubeconfig
kubectl config set-credentials ccd --client-certificate=ccd.crt --client-key=ccd.key --embed-certs --kubeconfig=ccd.kubeconfig
kubectl config set-context ccd --cluster=prod --user=ccd --kubeconfig=ccd.kubeconfig
kubectl config use-context ccd --kubeconfig=ccd.kubeconfig
```

For Amazon EKS:

```text
aws eks update-kubeconfig --name prod-eks --role-arn arn:aws:iam::111122223333:role/ccd-reader --alias ccd --kubeconfig ccd.kubeconfig
```

Then enter the path of `ccd.kubeconfig` in the connection. Test the access with these commands:

```text
kubectl --kubeconfig ccd.kubeconfig auth can-i list nodes
kubectl --kubeconfig ccd.kubeconfig auth can-i list secrets
```

The first command must give `yes`. The second command must give `no`.

## Certificate check and proxy

The tool reads the kubeconfig at each test and each fetch. It never copies the file or its credentials. A context fails the test and the fetch when it has one of these settings:

- **`insecure-skip-tls-verify: true`.** Without the certificate check, another server can act as the cluster. That server then gets the credentials of the user. Add the CA of the cluster to the kubeconfig, and remove this setting.
- **`proxy-url`.** A proxy can read and change the requests and the answers. The guard of the tool cannot control what the proxy sends to the cluster. Use a context with no proxy.
- **An `http` address that is not on this computer.** The network can then read the credentials. Use the `https` address of the cluster. An `http` address on this computer is permitted.

A kubeconfig can run a login command, for example `aws eks get-token`. The tool runs this command with the permissions of the user, the same as `kubectl`. Thus the Kubernetes connector works only when the server of the tool binds to `127.0.0.1`.

The tool ignores the proxy environment variables (HTTP_PROXY, HTTPS_PROXY).

Known limit: the error output of a login command goes to the terminal of `ccd start`, the same as with kubectl.
