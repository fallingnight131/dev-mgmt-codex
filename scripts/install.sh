#!/bin/sh
set -eu
version=0.1.0
url="https://github.com/fallingnight131/dev-mgmt-codex/releases/download/v$version"
mode=release
dir=
confirm=true
while [ "$#" -gt 0 ]; do
    case "$1" in
        --source) mode=source ;;
        --archives) shift; dir=$1; mode=archives ;;
        --check) confirm=false ;;
        *) echo 'Usage: install.sh [--source | --archives DIR] [--check]' >&2; exit 2 ;;
    esac
    shift
done

case "$(uname -s)" in
    Darwin) system=darwin ;;
    Linux) system=linux ;;
    *) echo 'Use install.ps1 on Windows.' >&2; exit 1 ;;
esac
case "$(uname -m)" in
    arm64|aarch64) arch=arm64 ;;
    x86_64|amd64) arch=amd64 ;;
    *) echo 'Unsupported architecture' >&2; exit 1 ;;
esac

for exe in git codex; do command -v "$exe" >/dev/null; done
tmp=$(mktemp -d "${TMPDIR:-/tmp}/dev-mgmt.XXXXXXXX")
cleanup() {
    rm -f -- "$tmp/dev-mgmt" "$tmp/download.zip" "$tmp/SHA256SUMS"
    rmdir -- "$tmp"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
if [ "$mode" = source ]; then
    root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
    (cd "$root" && CGO_ENABLED=0 GOWORK=off go build -mod=readonly -buildvcs=false -trimpath -o "$tmp/dev-mgmt" .)
else
    name="dev-mgmt_${version}_${system}_${arch}.zip"
    if [ "$mode" = release ]; then
        curl -fLsS --proto '=https' --proto-redir '=https' "$url/SHA256SUMS" -o "$tmp/SHA256SUMS"
        curl -fLsS --proto '=https' --proto-redir '=https' "$url/$name" -o "$tmp/download.zip"
    else
        cp "$dir/SHA256SUMS" "$tmp/SHA256SUMS"
        cp "$dir/$name" "$tmp/download.zip"
    fi
    expected=$(awk -v n="$name" '$2 == n {print $1}' "$tmp/SHA256SUMS")
    if command -v sha256sum >/dev/null; then
        actual=$(sha256sum "$tmp/download.zip" | awk '{print $1}')
    else
        actual=$(shasum -a 256 "$tmp/download.zip" | awk '{print $1}')
    fi
    if [ "${#expected}" != 64 ] || [ "$actual" != "$expected" ]; then
        echo 'SHA-256 mismatch' >&2; exit 1
    fi
    unzip -p "$tmp/download.zip" dev-mgmt > "$tmp/dev-mgmt"
    chmod 700 "$tmp/dev-mgmt"
fi
"$tmp/dev-mgmt" install --json "{\"confirm\":$confirm}"
