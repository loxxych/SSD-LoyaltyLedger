#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 3 ]]; then
  echo "Usage: bash scripts/sbom.sh CODE_REVISION IMAGE_TAR_GZ OUTPUT_DIR" >&2
  exit 2
fi

revision=$(git rev-parse --verify "${1}^{commit}")
archive=$2
output_dir=$3
syft_image=anchore/syft:v1.57.1@sha256:03215d0e98b661d0ecbc8575dbc14d65be1743b5de5df6410aecb7e80f95b060

scan_dir=$(mktemp -d)
scan_dir=$(cd "$scan_dir" && pwd -P)
trap 'rm -rf -- "$scan_dir"' EXIT
mkdir "$scan_dir/source"
git archive "$revision" | tar -xf - -C "$scan_dir/source"
gzip -dc "$archive" > "$scan_dir/image.tar"

python3 - "$scan_dir/image.tar" "$revision" "$archive" "$syft_image" > "$scan_dir/run-info.json" <<'PY'
import hashlib
import json
from pathlib import Path
import sys
import tarfile

tar_path, revision, archive, syft_image = sys.argv[1:]
with tarfile.open(tar_path) as image:
    manifests = json.load(image.extractfile("manifest.json"))
    entries = json.load(image.extractfile("index.json"))["manifests"]
    if len(manifests) != 1 or len(entries) != 1:
        raise SystemExit("Expected a Docker save archive with one tagged image and one platform.")
    manifest = manifests[0]
    config = json.load(image.extractfile(manifest["Config"]))
    if config["config"]["Labels"].get("org.opencontainers.image.revision") != revision:
        raise SystemExit("The image revision label does not match CODE_REVISION.")
    metadata = {
        "source_commit": revision,
        "source_kind": "git archive",
        "image_id": entries[0]["digest"],
        "image_tags": manifest["RepoTags"],
        "image_platform": f"{config['os']}/{config['architecture']}",
        "image_archive": Path(archive).name,
        "image_archive_sha256": hashlib.sha256(Path(archive).read_bytes()).hexdigest(),
        "syft_image": syft_image,
        "syft_version": "1.57.1",
        "scope": "squashed",
        "format": "cyclonedx-json",
        "source_target": "dir:/scan/source",
        "image_target": "docker-archive:/scan/image.tar",
    }
    print(json.dumps(metadata, indent=2))
PY

scan() {
  docker run --rm --network none \
    -e SYFT_CHECK_FOR_APP_UPDATE=false \
    --mount "type=bind,source=$scan_dir,target=/scan,readonly" \
    "$syft_image" scan "$@" --scope squashed -o cyclonedx-json
}
read -r image_tag image_id < <(python3 - "$scan_dir/run-info.json" <<'PY_INFO'
import json
from pathlib import Path
import sys

metadata = json.loads(Path(sys.argv[1]).read_text())
print(metadata["image_tags"][0], metadata["image_id"])
PY_INFO
)
scan dir:/scan/source --source-name LoyaltyLedger --source-version "$revision" > "$scan_dir/source.cdx.json"
scan docker-archive:/scan/image.tar --source-name "$image_tag" --source-version "$image_id" > "$scan_dir/image.cdx.json"

mkdir -p "$output_dir"
cp "$scan_dir/source.cdx.json" "$scan_dir/image.cdx.json" "$scan_dir/run-info.json" "$output_dir/"
