#!/bin/sh
# Installs ccd, the program of Cloud Cost Detective, from a GitHub release on macOS or Linux.
#
#   curl -fsSL https://raw.githubusercontent.com/PanGan21/cloud-cost-detective/master/scripts/install.sh | sh
#
# Environment variables:
#   CCD_VERSION       The release to install, for example v0.1.0. The default is the latest release.
#   CCD_INSTALL_DIR   The folder for the program. The default is ~/.local/bin.
#   CCD_DOWNLOAD_URL  The folder with the release files, for example a mirror. The default is GitHub.
set -eu

repo="PanGan21/cloud-cost-detective"
docs="https://pangan21.github.io/cloud-cost-detective/getting-started/install/"

fail() {
	printf 'Error: %s\n' "$1" >&2
	exit 1
}

has() {
	command -v "$1" >/dev/null 2>&1
}

detect_os() {
	case "$(uname -s)" in
	Darwin) echo darwin ;;
	Linux) echo linux ;;
	MINGW* | MSYS* | CYGWIN*) fail "This script is for macOS and Linux. On Windows, use the Docker image: https://pangan21.github.io/cloud-cost-detective/getting-started/install/" ;;
	*) fail "There is no release for $(uname -s). Build ccd from the source code: https://github.com/$repo" ;;
	esac
}

detect_arch() {
	arch="$(uname -m)"
	# A terminal under Rosetta shows x86_64 on an Apple silicon Mac. The arm64 program is the correct one.
	if [ "$arch" = x86_64 ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || true)" = 1 ]; then
		arch=arm64
	fi
	case "$arch" in
	x86_64 | amd64) echo amd64 ;;
	arm64 | aarch64) echo arm64 ;;
	*) fail "There is no release for the processor type $arch. Build ccd from the source code: https://github.com/$repo" ;;
	esac
}

download() {
	if has curl; then
		curl -fsSL --proto '=https' --tlsv1.2 -o "$2" "$1" || fail "Cannot download $1. Check the network connection and the version."
	elif has wget; then
		wget -q --https-only -O "$2" "$1" || fail "Cannot download $1. Check the network connection and the version."
	else
		fail "This script needs curl or wget. Install one of them, then run the script again."
	fi
}

sha256() {
	if has sha256sum; then
		sha256sum "$1" | awk '{ print $1 }'
	elif has shasum; then
		shasum -a 256 "$1" | awk '{ print $1 }'
	else
		fail "This script needs sha256sum or shasum to verify the download. Install one of them, then run the script again."
	fi
}

release_url() {
	if [ -n "${CCD_DOWNLOAD_URL:-}" ]; then
		case "$CCD_DOWNLOAD_URL" in
		https://*) echo "${CCD_DOWNLOAD_URL%/}" ;;
		*) fail "CCD_DOWNLOAD_URL must start with https://. Set it to an HTTPS address, then run the script again." ;;
		esac
	elif [ -n "${CCD_VERSION:-}" ]; then
		echo "https://github.com/$repo/releases/download/v${CCD_VERSION#v}"
	else
		echo "https://github.com/$repo/releases/latest/download"
	fi
}

main() {
	os="$(detect_os)"
	arch="$(detect_arch)"
	archive="ccd_${os}_${arch}.tar.gz"
	url="$(release_url)"
	dir="${CCD_INSTALL_DIR:-$HOME/.local/bin}"

	tmp="$(mktemp -d)"
	trap 'rm -rf "$tmp"' EXIT

	echo "Downloading $url/$archive"
	download "$url/$archive" "$tmp/$archive"
	download "$url/SHA256SUMS" "$tmp/SHA256SUMS"

	expected="$(awk -v file="$archive" '$2 == file || $2 == "*" file { print $1 }' "$tmp/SHA256SUMS")"
	[ -n "$expected" ] || fail "SHA256SUMS has no line for $archive. Try another version."
	actual="$(sha256 "$tmp/$archive")"
	[ "$actual" = "$expected" ] || fail "The checksum of $archive is not correct. The download is damaged or changed. Run the script again."

	tar -xzf "$tmp/$archive" -C "$tmp" ccd || fail "Cannot extract ccd from $archive."

	mkdir -p "$dir" || fail "Cannot make the folder $dir. Set CCD_INSTALL_DIR to a folder that you can write to."
	[ -w "$dir" ] || fail "You cannot write to $dir. Set CCD_INSTALL_DIR to another folder, or run this command: curl -fsSL https://raw.githubusercontent.com/$repo/master/scripts/install.sh | sudo CCD_INSTALL_DIR=$dir sh"
	# Test the new program before it replaces the old one.
	version="$("$tmp/ccd" --version 2>&1)" || fail "ccd does not start on this system: $version. Check the system requirements at $docs"
	# A copy and a rename replace the program in one step, also when ccd runs.
	cp "$tmp/ccd" "$dir/.ccd.new"
	chmod 755 "$dir/.ccd.new"
	mv -f "$dir/.ccd.new" "$dir/ccd"

	echo "Installed $version in $dir/ccd"
	case ":$PATH:" in
	*":$dir:"*) ;;
	*) echo "The folder $dir is not in your PATH. Add this line to your shell profile, then open a new terminal: export PATH=\"$dir:\$PATH\"" ;;
	esac
	echo "Next step: run 'ccd start' to open Cloud Cost Detective in your browser."
}

main "$@"
