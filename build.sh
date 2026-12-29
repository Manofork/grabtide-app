#!/usr/bin/env bash
# Builds dist/<Name>-Setup-<version>.exe. Needs Go, Python 3, makensis and
# go-winres (go install github.com/tc-hib/go-winres@latest).
set -euo pipefail
cd "$(dirname "$0")"
get() { python3 -c "import json;print(json.load(open('internal/brand/brand.json'))['$1'])"; }
NAME=$(get name) ID=$(get id) VERSION=$(get version) PUBLISHER=$(get publisher) CONTACT=$(get contact)
OUT="$PWD/dist" ; APP="$OUT/app"
rm -rf "$OUT" && mkdir -p "$APP"
python3 tools/winres.py
export GOOS=windows GOARCH=amd64 CGO_ENABLED=0
go build -trimpath -ldflags "-s -w -H windowsgui" -o "$APP/$NAME.exe" ./cmd/app
go build -trimpath -ldflags "-s -w" -o "$APP/$ID-host.exe" ./cmd/host
python3 tools/brand.py "$APP/extension"
python3 tools/licenses.py "$APP/LICENSES.txt"
makensis -V2 -DNAME="$NAME" -DID="$ID" -DVERSION="$VERSION" -DPUBLISHER="$PUBLISHER" -DCONTACT="$CONTACT" -DSRC="$APP" -DICON="$PWD/cmd/app/icon.ico" \
  -DOUT="$OUT/$NAME-Setup-$VERSION.exe" installer/setup.nsi
(cd "$APP/extension" && python3 -c "import shutil,sys; shutil.make_archive(sys.argv[1],'zip','.')" "$OUT/$NAME-extension-$VERSION")
ls -la "$OUT"
