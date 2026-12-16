#!/usr/bin/env bash
# Run this checkout through LibraVDB without editing the consumer.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
apex=$(cd "$here/../.." && pwd)
consumer=$(cd "${1:?supply the LibraVDB checkout path}" && pwd)
temp=$(mktemp -d)
trap 'rm -r -- "$temp"' EXIT
export GOWORK=off
cd "$consumer"
cp go.mod "$temp/consumer.mod"
cp go.sum "$temp/consumer.sum"
go mod edit -modfile="$temp/consumer.mod" -replace="github.com/xDarkicex/apexJSON/v2=$apex"
python3 - "$here" "$temp" <<'PY'
import json, pathlib, sys
here, temp = map(pathlib.Path, sys.argv[1:])
source = here / "apex_consumer_test.go"
target = pathlib.Path.cwd() / "libravdb" / source.name
(temp / "overlay.json").write_text(json.dumps({"Replace": {str(target): str(source)}}))
PY
go test -modfile="$temp/consumer.mod" -overlay="$temp/overlay.json" -run '^$' \
  -bench '^BenchmarkApex(Consumer|Membership|SQLQuery)$' -benchmem \
  -benchtime=350ms -count=5 ./libravdb
