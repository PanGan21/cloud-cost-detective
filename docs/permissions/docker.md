# Docker connector: minimum access

The Docker connector reads the CPU and memory use of the containers on one Docker host. It reads the Docker API through the Unix socket of the daemon, for example `/var/run/docker.sock`.

## Socket access gives full control of the host

The Docker socket has no read-only mode. A process that can open the socket can start a container with the root folder of the host as a volume. That container can then change each file of the host. Thus access to the socket is the same as root access to the host.

The tool sends only read requests, and a guard in the tool blocks each other request before it leaves the computer. But the guard is part of the tool. For a control outside the tool, give the tool a socket proxy that permits only these requests (see below).

## The four requests

| Request | Use |
|---|---|
| `GET /version` | The version of Docker and of its API |
| `GET /v<version>/info` | The host name, the CPU count, and the memory of the host |
| `GET /v<version>/containers/json` | The list of running containers |
| `GET /v<version>/containers/<id>/stats` | The CPU and memory use of one container, with `stream=false` and `one-shot=true` |

`<version>` is the API version of the daemon, for example `1.41`. `<id>` is a container ID of 64 hexadecimal characters. The tool needs Docker 20.10 (API 1.41) or later.

## A socket proxy that permits only these requests

This nginx configuration makes a second socket at `/run/ccd/docker.sock`. It sends the four requests to the Docker socket. It refuses each other request with the status 403.

```nginx
upstream docker {
    server unix:/var/run/docker.sock;
}

server {
    listen unix:/run/ccd/docker.sock;

    location = /version {
        limit_except GET { deny all; }
        proxy_pass http://docker;
    }

    location ~ ^/v1\.[0-9]+/(info|containers/json)$ {
        limit_except GET { deny all; }
        proxy_pass http://docker;
    }

    location ~ ^/v1\.[0-9]+/containers/[0-9a-f]{64}/stats$ {
        limit_except GET { deny all; }
        proxy_pass http://docker;
    }

    location / {
        return 403;
    }
}
```

Do these steps:

1. Make the folder `/run/ccd`. Give it to the user that runs the tool, with the permission `0700`.
2. Run nginx with a user that can open `/var/run/docker.sock`. Then nginx makes the socket `/run/ccd/docker.sock`.
3. Enter `/run/ccd/docker.sock` in the socket field of the connection.
4. Do not add the user of the tool to the group `docker`.

Then a process of the user of the tool can only read the version, the host data, the list of containers, and the statistics of a container. It cannot read the logs, the environment variables, or the configuration of a container.

## Remote hosts

The connector reads only a local socket. For a remote host, run the tool on that host. You can also forward the socket over SSH, for example:

```text
ssh -L /tmp/docker.sock:/var/run/docker.sock host-1
```

Then enter `/tmp/docker.sock` in the socket field. Forward the socket of the proxy, not the Docker socket, when the remote host has the proxy.
