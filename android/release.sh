#!/usr/bin/env bash
set -euo pipefail
if [[ $# != 3 ]]; then
    echo "Usage: release.sh VERSION_CODE VERSION_NAME OUTPUT_DIR" >&2
    exit 2
fi
version_code=$1
version_name=$2
output_dir=$3
[[ "$version_code" =~ ^[1-9][0-9]{0,9}$ && "$version_code" -le 2100000000 ]]
[[ "$version_name" =~ ^[0-9][A-Za-z0-9._+-]{0,39}$ ]]
[[ -n "${ANDROID_HOME:-}" && -n "${JAVA_HOME:-}" ]]
sign_dir=${FRUNICATE_ANDROID_SIGNING_DIR:-"$HOME/.local/share/frunicate/android-signing"}
[[ -f "$sign_dir/release.p12" && -f "$sign_dir/password" ]]
project=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
tools_dir="$ANDROID_HOME/build-tools/34.0.0"
export PATH="$JAVA_HOME/bin:$PATH"
staging=$(mktemp -d)
trap 'rm -rf "$staging"' EXIT
mkdir -p "$output_dir"

"$project/gradlew" -p "$project" :app:assembleRelease \
    -PFrunicateVersionCode="$version_code" -PFrunicateVersionName="$version_name"
apk="frunicate-$version_code.apk"
"$tools_dir/zipalign" -p -f 4 "$project/app/build/outputs/apk/release/app-release-unsigned.apk" "$staging/aligned.apk"
"$tools_dir/apksigner" sign --ks "$sign_dir/release.p12" --ks-key-alias frunicate-release \
    --ks-pass "file:$sign_dir/password" --out "$staging/$apk" "$staging/aligned.apk"
"$tools_dir/apksigner" verify "$staging/$apk"
# App Links verification needs the signing certificate fingerprint in the
# manifest (the server answers /.well-known/assetlinks.json from it).
cert_sha=$("$tools_dir/apksigner" verify --print-certs "$staging/$apk" \
    | sed -n 's/^.*certificate SHA-256 digest: //p' | head -1 \
    | tr 'a-f' 'A-F' | sed -E 's/../&:/g; s/:$//')
python3 - "$staging/$apk" "$version_code" "$version_name" "$cert_sha" <<'PY'
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path
import sys

apk = Path(sys.argv[1])
with apk.open("rb") as file:
    checksum = hashlib.file_digest(file, "sha256").hexdigest()
manifest = {
    "versionCode": int(sys.argv[2]),
    "versionName": sys.argv[3],
    "size": apk.stat().st_size,
    "sha256": checksum,
    "certSha256": sys.argv[4],
    "publishedAt": datetime.now(timezone.utc).isoformat(timespec="seconds"),
}
apk.with_suffix(".json").write_text(json.dumps(manifest) + "\n")
PY
install -m 0644 "$staging/$apk" "$output_dir/$apk"
install -m 0644 "$staging/frunicate-$version_code.json" "$output_dir/frunicate-$version_code.json"
