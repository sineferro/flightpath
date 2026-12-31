#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Writes the Go code of internal/nmxc/pb/nmx_c.proto beside it, or into DIRECTORY. buf compiles it, so no protoc is needed. The
# file is NVIDIA's and stays as it is, so the Go package that it does not name is given here.
# Usage: scripts/generate.sh [DIRECTORY]
set -euo pipefail
opt='["paths=source_relative","Mnmx_c.proto=github.com/sineferro/flightpath/internal/nmxc/pb"]'
${GO:-go} run github.com/bufbuild/buf/cmd/buf@v1.76.0 generate internal/nmxc/pb -o "${1:-internal/nmxc/pb}" \
  --template '{"version":"v2","plugins":[
  {"local":["go","run","google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12"],"out":".","opt":'"$opt"'},
  {"local":["go","run","google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.2"],"out":".","opt":'"$opt"'}]}'
