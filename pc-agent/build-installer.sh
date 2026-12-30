#!/usr/bin/env bash
# Builds the Windows installer (NSIS) around an already-built agent binary.
#
# makensis does not have to be installed system-wide: set NSIS_BIN to a
# directory containing it (and NSISDIR to its share/nsis), which is how it runs
# here without root.
#
# Usage: ./build-installer.sh [version]
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
version=${1:-$(sed -nE 's/^version = "([^"]+)"/\1/p' "$here/Cargo.toml" | head -1)}

exe="$here/target/x86_64-pc-windows-msvc/release/frunicate-agent.exe"
if [[ ! -f "$exe" ]]; then
  echo "agent binary missing: $exe (run build-windows.sh first)" >&2
  exit 1
fi

nsis_bin=${NSIS_BIN:-/tmp/nsis/root/usr/bin}
export PATH="$nsis_bin:$PATH"
export NSISDIR=${NSISDIR:-/tmp/nsis/root/usr/share/nsis}

if ! command -v makensis >/dev/null 2>&1; then
  echo "makensis not found (set NSIS_BIN)" >&2
  exit 1
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cp "$exe" "$work/frunicate-agent.exe"
cp "$here/installer/windows.nsi" "$work/windows.nsi"

cd "$work"
makensis -V2 -DVERSION="$version" windows.nsi
artifact="frunicate-agent-setup-windows-x64-$version.exe"
mv "$artifact" "$here/target/"
echo "built: $here/target/$artifact"
