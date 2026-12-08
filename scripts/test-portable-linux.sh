#!/usr/bin/env bash
set -euo pipefail

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
CGO_ENABLED=0 go build -trimpath -o "$work/v4dns" ./cmd/v4dns
headers=$(readelf -l "$work/v4dns")
if grep -q 'Requesting program interpreter' <<< "$headers"; then
  echo 'Portable binary unexpectedly needs a dynamic loader.' >&2
  exit 1
fi

for entry in debian=docker.io/library/debian:12-slim alpine=docker.io/library/alpine:3 fedora=docker.io/library/fedora:43; do
  distro=${entry%%=*}
  image=${entry#*=}
  echo "Checking $image"
  result=$(docker run --rm --network none --read-only --cap-drop ALL \
    --security-opt no-new-privileges -v "$work/v4dns:/v4dns:ro" "$image" /v4dns doctor --json)
  python3 -c 'import json,sys; d=json.loads(sys.argv[2]); assert d["os_id"] == sys.argv[1], d; assert d["kernel"] == "linux", d; assert d["resolver_manager"] in {"unknown", "static-resolv.conf"}, d; assert not d["ipv6_default_route"], d' "$distro" "$result"
  docker run --rm --network none --read-only --cap-drop ALL \
    --security-opt no-new-privileges -v "$work/v4dns:/v4dns:ro" "$image" \
    /v4dns plan --dns-v4 192.0.2.53 --ipv6 off | grep -F 'No writable DNS provider'
done
