#!/bin/sh
set -eu

. "$(dirname "$0")/libopenmpt.lock"
printf 'libopenmpt-%s-macos%s-universal.dylib\n' "$LIBOPENMPT_VERSION" "$MACOS_MIN"
