#!/usr/bin/env bash
# Writes THIRD_PARTY_NOTICES.md from the Go modules, web packages, fonts, and DuckDB parts in the ccd release builds.
# Usage: scripts/third-party-notices.sh
# Needs go, node, curl, and web/node_modules (run "cd web && npm ci" first). It reads DuckDB license texts from GitHub.
set -euo pipefail

cd "$(dirname "$0")/.."
out=THIRD_PARTY_NOTICES.md
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

targets="darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64"

fail() {
  echo "third-party-notices: $*" >&2
  exit 1
}

[ -d web/node_modules ] || fail "web/node_modules is missing. Run \"cd web && npm ci\", then run this script again."

# license_of prints the SPDX names of the licenses in a license file, joined with " AND ".
# GPL-family and unknown texts stop the script: such a license needs a decision before a release.
license_of() {
  local f=$1 found=()
  grep -q "GNU AFFERO GENERAL PUBLIC" "$f" && fail "$2 has an AGPL license ($f). Remove the dependency or get a decision."
  grep -q "GNU LESSER GENERAL PUBLIC" "$f" && fail "$2 has an LGPL license ($f). Remove the dependency or get a decision."
  grep -q "GNU GENERAL PUBLIC" "$f" && fail "$2 has a GPL license ($f). Remove the dependency or get a decision."
  grep -q "Mozilla Public License" "$f" && found+=("MPL-2.0")
  grep -q "Apache License" "$f" && grep -q "Version 2.0" "$f" && found+=("Apache-2.0")
  # The OFL text also has the MIT sentence, so an OFL file is not MIT.
  if ! grep -q "SIL OPEN FONT LICENSE" "$f" && grep -q "Permission is hereby granted, free of charge" "$f"; then
    found+=("MIT")
  fi
  grep -qi "Permission to use, copy, modify, and/or distribute this software for any" "$f" && found+=("ISC")
  grep -q "This is free and unencumbered software" "$f" && found+=("Unlicense")
  grep -q "SIL OPEN FONT LICENSE" "$f" && found+=("OFL-1.1")
  if grep -qE "Redistribution and use (of this software )?in source and binary forms" "$f"; then
    if grep -qiE "Neither the name|names of its contributors|name of the copyright holder" "$f"; then
      found+=("BSD-3-Clause")
    else
      found+=("BSD-2-Clause")
    fi
  fi
  [ ${#found[@]} -gt 0 ] || fail "the license of $2 is unknown ($f). Add its pattern to license_of, or get a decision."
  local IFS=$'\n'
  printf '%s\n' "${found[*]}" | sort -u | paste -sd ' ' - | sed 's/ / AND /g'
}

# license_file prints the license file in a folder. It stops the script when there is none.
license_file() {
  local f
  f="$(find "$1" -maxdepth 1 -type f \( -iname 'LICENSE*' -o -iname 'LICENCE*' -o -iname 'COPYING*' \) | sort | head -n 1)"
  [ -n "$f" ] || fail "$2 has no license file in $1."
  echo "$f"
}

# keep stores a license text once and records the component that uses it.
# The texts directory has one file for each distinct text and a .users file with the components that use it.
mkdir "$tmp/texts"
keep() {
  local file=$1 component=$2 sum
  sum="$(shasum -a 256 "$file" | cut -c1-16)"
  [ -f "$tmp/texts/$sum" ] || cp "$file" "$tmp/texts/$sum"
  echo "$component" >> "$tmp/texts/$sum.users"
}

# Go modules: the union of the modules linked into ccd for each release target.
for t in $targets; do
  GOOS=${t%/*} GOARCH=${t#*/} CGO_ENABLED=1 go list -deps \
    -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/ccd
done | sort -u > "$tmp/go.txt"

{
  echo "| Module | Version | License |"
  echo "|---|---|---|"
  goversion="$(go env GOVERSION)"
  golicense="$(go env GOROOT)/LICENSE"
  # Some Go packages, for example Homebrew, do not install the LICENSE file.
  if [ ! -f "$golicense" ]; then
    golicense="$tmp/go-LICENSE"
    curl -fsSL "https://raw.githubusercontent.com/golang/go/$goversion/LICENSE" -o "$golicense" \
      || fail "cannot download the Go license for $goversion. Check the network."
  fi
  license="$(license_of "$golicense" "Go")"
  echo "| [Go standard library](https://go.dev/) | $goversion | $license |"
  keep "$golicense" "Go standard library"
  while read -r path version dir; do
    [ -n "$dir" ] || fail "the module $path@$version is not in the module cache. Run \"go mod download\" first."
    f="$(license_file "$dir" "$path")"
    license="$(license_of "$f" "$path")"
    echo "| [$path](https://pkg.go.dev/$path@$version) | $version | $license |"
    keep "$f" "$path"
    for n in $(find "$dir" -maxdepth 1 -type f -iname 'NOTICE*' | sort); do keep "$n" "$path (NOTICE)"; done
  done < "$tmp/go.txt"
} > "$tmp/go.md"

# Web packages: the production dependencies in web/package-lock.json. Development tools are not in the bundle.
node -e '
const lock = require(process.argv[1]);
for (const [key, p] of Object.entries(lock.packages)) {
  if (!key || p.dev || p.devOptional) continue;
  console.log(key, key.replace(/^.*node_modules\//, ""), p.version);
}' "$PWD/web/package-lock.json" | sort -k2 > "$tmp/npm.txt"

{
  echo "| Package | Version | License |"
  echo "|---|---|---|"
  while read -r key name version; do
    f="$(license_file "web/$key" "$name")"
    license="$(license_of "$f" "$name")"
    echo "| [$name](https://www.npmjs.com/package/$name/v/$version) | $version | $license |"
    keep "$f" "$name"
  done < "$tmp/npm.txt"
} > "$tmp/npm.md"

# DuckDB: the duckdb-go-bindings version v0.MMmmpp holds the DuckDB version MM.mm.pp.
bindings="$(awk '$1 == "github.com/duckdb/duckdb-go-bindings" { print $2 }' "$tmp/go.txt")"
[ -n "$bindings" ] || fail "github.com/duckdb/duckdb-go-bindings is not a dependency of ccd. Update the DuckDB part of this script."
n="${bindings#v0.}"
n="${n%%.*}"
duckdb="v$((10#$n / 10000)).$((10#$n / 100 % 100)).$((10#$n % 100))"

# The parts of DuckDB that the prebuilt static libraries link into ccd.
# The tpch and tpcds extensions are in the libraries, but the linker drops them because no code calls them.
# Check this with "nm <ccd> | grep -ci tpch" (0 expected) when the DuckDB version changes.
duckdb_parts="
DuckDB|LICENSE
fastpforlib|third_party/fastpforlib/LICENSE
fmt|third_party/fmt/LICENSE
FSST|third_party/fsst/LICENSE
HyperLogLog|third_party/hyperloglog/LICENSE
Mbed TLS|third_party/mbedtls/LICENSE
miniz|third_party/miniz/LICENSE
libpg_query|third_party/libpg_query/LICENSE
RE2|third_party/re2/LICENSE
skiplist|third_party/skiplist/LICENSE
utf8proc|third_party/utf8proc/LICENSE
yyjson|third_party/yyjson/LICENSE
Zstandard|third_party/zstd/LICENSE
Parquet and Thrift (parquet extension)|third_party/parquet/LICENSE
Snappy (parquet extension)|third_party/snappy/LICENSE
LZ4 (parquet extension)|third_party/lz4/LICENSE
Brotli (parquet extension)|third_party/brotli/LICENSE
ICU (icu extension)|extension/icu/third_party/icu/LICENSE
"

{
  echo "| Component | License | License file |"
  echo "|---|---|---|"
  echo "$duckdb_parts" | while IFS='|' read -r name path; do
    [ -n "$name" ] || continue
    url="https://github.com/duckdb/duckdb/blob/$duckdb/$path"
    f="$tmp/duckdb-$(echo "$name" | tr -c 'A-Za-z0-9' '-')"
    curl -fsSL "https://raw.githubusercontent.com/duckdb/duckdb/$duckdb/$path" -o "$f" \
      || fail "cannot download $url. Check the network and the DuckDB version $duckdb."
    case "$name" in
      # Mbed TLS is under Apache-2.0 OR GPL-2.0-or-later. ccd uses it under Apache-2.0.
      "Mbed TLS") license="Apache-2.0 (chosen from Apache-2.0 OR GPL-2.0-or-later)" ;;
      ICU*) license="Unicode-3.0 AND ICU" ;;
      *) license="$(license_of "$f" "DuckDB $name")" ;;
    esac
    echo "| $name | $license | [$path]($url) |"
    keep "$f" "DuckDB: $name"
  done
} > "$tmp/duckdb.md"

{
  echo "| Font | License | License file |"
  echo "|---|---|---|"
  for f in web/public/licenses/*.txt; do
    name="$(basename "$f" .txt)"
    license="$(license_of "$f" "$name")"
    echo "| $name | $license | [$f]($f) |"
  done
} > "$tmp/fonts.md"

{
  cat <<EOF
# Third-party notices

The \`ccd\` program contains the software in this file. Each part has its own license. This file gives the license name and a link for each part. The full license texts are at the end.

Do not edit this file. To make it again, run \`scripts/third-party-notices.sh\`.

## Go modules

These modules are in the \`ccd\` builds for macOS, Linux, and Windows. Some modules are only in the build for one operating system. \`ccd\` uses each module without changes. The link of each module goes to its source code, also for the modules under MPL-2.0.

EOF
  cat "$tmp/go.md"
  cat <<EOF

## Web interface

These packages are in the web interface that \`ccd\` contains.

EOF
  cat "$tmp/npm.md"
  cat <<EOF

## Fonts

The web interface contains the Atkinson Hyperlegible Next and Atkinson Hyperlegible Mono fonts.

EOF
  cat "$tmp/fonts.md"
  cat <<EOF

## DuckDB

\`ccd\` contains DuckDB $duckdb as a static library. These parts of DuckDB are in the library.

EOF
  cat "$tmp/duckdb.md"
  cat <<EOF

## License texts

EOF
  for users in "$tmp"/texts/*.users; do sort -u "$users" | head -n 1 | tr '\n' '\t'; echo "${users%.users}"; done \
    | sort -f | cut -f 2 > "$tmp/order"
  while read -r f; do
    echo "<details>"
    echo "<summary>$(sort -u "$f.users" | paste -sd ',' - | sed 's/,/, /g')</summary>"
    echo
    echo '~~~text'
    cat "$f"
    [ -z "$(tail -c 1 "$f")" ] || echo
    echo '~~~'
    echo
    echo "</details>"
    echo
  done < "$tmp/order"
} > "$out"

echo "Wrote $out."
