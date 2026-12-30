#!/usr/bin/env bash
# Cross-builds the Windows agent with the MSVC ABI from Linux or WSL.
#
# No Visual Studio is needed: cargo-xwin downloads the MSVC CRT and the Windows
# SDK from Microsoft, and LLVM's clang-cl/lld-link do the compiling, so the
# result links against the same libraries an MSVC build would.
#
# Required once:
#   - LLVM (clang + lld): set LLVM_DIR to its bin directory
#   - cargo-xwin: cargo install cargo-xwin (or grab a release binary)
#
# Usage: ./build-windows.sh [extra cargo args]
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
llvm_dir=${LLVM_DIR:-/tmp/llvm/LLVM-19.1.7-Linux-X64/bin}

if [[ ! -x "$llvm_dir/clang-cl" ]]; then
  echo "clang-cl not found in $llvm_dir (set LLVM_DIR)" >&2
  exit 1
fi

export PATH="$llvm_dir:$HOME/.cargo/bin:$PATH"

if command -v cargo-xwin >/dev/null 2>&1; then
  xwin=cargo-xwin
else
  echo "cargo-xwin not found (cargo install cargo-xwin)" >&2
  exit 1
fi

cd "$here"
"$xwin" build --target x86_64-pc-windows-msvc --release "$@"

artifact="target/x86_64-pc-windows-msvc/release/frunicate-agent.exe"
echo "built: $artifact"
