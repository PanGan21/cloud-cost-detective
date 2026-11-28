# Docker

The Docker connection reads the containers of one Docker host through its Unix socket. It gives the CPU and memory use of the host by its containers. The rules Idle compute and Oversized instances can then use these samples.

The connection needs Docker 20.10 (API 1.41) or later. It is not available on Windows, because Docker on Windows uses a named pipe. It needs a server on `127.0.0.1`.

!!! warning "Socket access gives full control of the host"
    The Docker socket has no read-only mode. A process that can open the socket can control the host. The tool sends only four GET requests, and a guard in the tool blocks each other request. For a control outside the tool, use a socket proxy. See [Docker permissions](../permissions/docker.md).

## Add the connection

```bash
ccd connections add docker
```

In the browser, open **Settings**, then **Connections**, then **Add connection**, and select **Docker**.

| Field | Default | Value |
|---|---|---|
| `socket` | The first path that exists: `/var/run/docker.sock`, then `~/.docker/run/docker.sock` | The path of the Docker socket. |
| `interval_hours` | 1 | 0, 1, or 2. |

A successful test says, for example, "Connected to Docker 27.3.1 on host-1. 6 containers run."

## How the values work

- **Memory.** The memory that the containers use, as a percent of the memory of the host. The inactive file cache does not count.
- **CPU.** The CPU time of the containers since the previous fetch, as a percent of all CPUs. Thus the value is the average of the interval.
- The first fetch only stores the state. CPU samples start with the next fetch.
- A CPU sample needs a fetch at most 2 hours after the previous fetch. For this reason, the interval is 1 hour by default and 2 hours at most.
- A container restart gives no CPU sample for that interval.
- Processes outside containers never count. Thus the values are the lowest possible use of the host. Each finding from these samples says so in its confidence reasons.

The name of each sample is the host name of Docker. Link it to the billing resource of the host on the Resource matching screen. See [Metrics and inventory](metrics-and-inventory.md#resource-matching).

## Fetch without a server

With the interval "Only when you run it" (0), run `ccd fetch` each hour from a scheduler:

```text
0 * * * * ccd fetch Docker
```

See [CLI and automation](cli-automation.md).

## A remote host

The connection reads a local socket only. For another host, run `ccd` on that host. Or forward the socket over SSH:

```bash
ssh -L /tmp/docker.sock:/var/run/docker.sock host-1
ccd connections set Docker socket /tmp/docker.sock
```

## Common problems

| Message | Fix |
|---|---|
| No Docker socket at /var/run/docker.sock. | Start Docker, or enter the path of its socket. |
| This user cannot open /var/run/docker.sock. | Add the user to the docker group, or use a user with access to the socket. |
| Docker 19.03 is too old. | Use Docker 20.10 or later. |
| No CPU sample for this interval: a container restarted. | No action. The next fetch gives a sample. |
