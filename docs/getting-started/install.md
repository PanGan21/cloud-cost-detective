# Install

Cloud Cost Detective is one program, `ccd`, with no runtime dependencies.

## System requirements

Builds exist for these systems:

- macOS 12 or later, on Apple silicon (arm64) and Intel (amd64).
- Linux on amd64 and arm64. On Linux, ccd needs glibc 2.28 or later, for example Ubuntu 20.04, Debian 10, RHEL 8 or later.
- Windows on amd64.

To see the glibc version of a Linux system, run `ldd --version`. Linux systems with musl in place of glibc, for example Alpine Linux, cannot run the build. On such a system, use the Docker image.

## Install methods

Select one method:

=== "Homebrew"

    For macOS and Linux:

    ```bash
    brew install pangan21/tap/ccd
    ```

    To get a new version later:

    ```bash
    brew upgrade ccd
    ```

=== "Install script"

    For macOS and Linux. The script downloads the release archive for your system and installs `ccd` in `~/.local/bin`. It needs no `sudo`:

    ```bash
    curl -fsSL https://raw.githubusercontent.com/PanGan21/cloud-cost-detective/master/scripts/install.sh | sh
    ```

    Environment variables change the defaults:

    | Variable | Use |
    |---|---|
    | `CCD_VERSION` | Install this version, for example `v0.1.0`. |
    | `CCD_INSTALL_DIR` | Install in this folder, for example `/usr/local/bin`. |
    | `CCD_DOWNLOAD_URL` | Download from a mirror. |

    ```bash
    curl -fsSL https://raw.githubusercontent.com/PanGan21/cloud-cost-detective/master/scripts/install.sh | CCD_VERSION=v0.1.0 sh
    ```

    To install in a folder that only the administrator can write to, for example `/usr/local/bin`, use `sudo` as in this command:

    ```bash
    curl -fsSL https://raw.githubusercontent.com/PanGan21/cloud-cost-detective/master/scripts/install.sh | sudo CCD_INSTALL_DIR=/usr/local/bin sh
    ```

    Put `CCD_INSTALL_DIR` after `sudo`, because `sudo` removes the variables that you set before it.

    The script verifies the checksum of the download. Before it replaces an old `ccd`, it starts the new program one time. If the new program cannot start, the script stops with an error and keeps the old program. [Troubleshooting](../troubleshooting.md#installation) explains each error of the script.

    Make sure that `~/.local/bin` is in your `PATH`. Read the script before you run it, if your security policy needs this.

=== "Docker"

    The image is on the GitHub Container Registry:

    ```bash
    docker run -p 127.0.0.1:8740:8740 -v ~/.cloud-cost-detective:/data ghcr.io/pangan21/cloud-cost-detective
    ```

    The container prints the address with the access token at start. Open that address in your browser.

    - `-p 127.0.0.1:8740:8740` publishes the port on this computer only. Other computers cannot reach the tool.
    - `-v ~/.cloud-cost-detective:/data` keeps your workspace on your computer when the container stops.

    On Linux, make the folder first, and add `--user "$(id -u):$(id -g)"`:

    ```bash
    mkdir -p ~/.cloud-cost-detective
    docker run --user "$(id -u):$(id -g)" -p 127.0.0.1:8740:8740 \
      -v ~/.cloud-cost-detective:/data ghcr.io/pangan21/cloud-cost-detective
    ```

    The program in the image runs as the user 65532. Without `--user`, that user cannot write to your folder. If the folder does not exist, Docker makes it with the owner root, and then the container cannot write to it either.

    In the container, upload each billing file in the browser. Imports from a local path and the command `ccd import` do not work with the container.

=== "Release archive"

    1. Open the [latest release](https://github.com/PanGan21/cloud-cost-detective/releases/latest).
    2. Download the archive for your system and the file `SHA256SUMS`. The archives are `ccd_<os>_<arch>.tar.gz`, for example `ccd_darwin_arm64.tar.gz`, and `ccd_windows_amd64.zip`.
    3. Check the archive:

        ```bash
        shasum -a 256 -c SHA256SUMS --ignore-missing     # macOS
        sha256sum -c SHA256SUMS --ignore-missing         # Linux
        ```

        You can also check the build provenance with the GitHub CLI:

        ```bash
        gh attestation verify ccd_darwin_arm64.tar.gz --repo PanGan21/cloud-cost-detective
        ```

    4. Extract the archive.
    5. Move `ccd` (`ccd.exe` on Windows) to a folder in your `PATH`.
    6. On macOS, the browser marks the downloaded file, and macOS then blocks the program. Remove the mark before the first start:

        ```bash
        xattr -d com.apple.quarantine ccd
        ```

        Homebrew and the install script do not need this step.

=== "From source"

    You need Go 1.25 or later, Node.js with npm, and a C compiler. The DuckDB driver uses cgo, so the build needs the C compiler.

    ```bash
    git clone https://github.com/PanGan21/cloud-cost-detective.git
    cd cloud-cost-detective
    make build
    ```

    `make build` builds the web UI and then writes the program to `bin/ccd`.

## Check the installation

```bash
ccd --version
```

## Start the tool

```bash
ccd start
```

The server starts on `127.0.0.1:8740` and opens your browser. The terminal shows the address with the access token:

```text
Started Cloud Cost Detective with workspace "default".
Open http://127.0.0.1:8740/?token=...
Press Ctrl+C to stop.
```

Useful options of `ccd start`:

| Option | Default | Use |
|---|---|---|
| `--port` | `8740` | Use another port. |
| `--no-browser` | Off | Do not open the browser. Open the printed address yourself. |
| `--host` | `127.0.0.1` | The address to bind to. Keep the default. See the note below. |
| `--allow-host` | None | Also accept requests for this host name, for example a proxy. |
| `--workspace` | `~/.cloud-cost-detective/default` | Use the workspace in this folder. |

!!! warning "Keep the server on 127.0.0.1"
    With another `--host`, other computers can try to reach the server. The tool then shows a warning. Imports from local paths stop. Kubernetes connections, Docker connections, connections with a CA file, and billing connections with the sign-in of this computer also stop.

!!! note "Docker and local files"
    In the container, the server binds to `0.0.0.0`. Thus the rules of the warning above apply, and imports from local paths are off. The command `ccd import` uses a local path, so it does not work with the container. Upload files in the browser. For billing connections, use an access key, a SAS token, or a service account key.

## Where the tool keeps data

The default workspace is the folder `~/.cloud-cost-detective/default`. It holds the database `ccd.duckdb`, the `archive` folder with a copy of each imported file, and a few small files. See [Workspaces](../guides/workspaces.md).

## Uninstall

1. Remove the program: `brew uninstall ccd`, or delete the `ccd` file.
2. To delete all data, delete the folder `~/.cloud-cost-detective`. To delete the secrets in the system keychain too, run `ccd workspace delete NAME` for each workspace first.
