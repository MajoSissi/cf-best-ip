#!/bin/sh
set -e

DATA="${CFBEST_DATA:-/data}"

# The container defaults to an unprivileged user, but a bind-mounted host
# directory (e.g. -v $(pwd)/data:/data) is usually owned by the host user.
# When started as root, fix ownership of the data directory once and then
# drop privileges so the process itself never runs as root.
if [ "$(id -u)" = "0" ]; then
	mkdir -p "$DATA"
	chown -R 65532:65532 "$DATA" 2>/dev/null || true
	exec su-exec 65532:65532 /cf-best-ip "$@"
fi

exec /cf-best-ip "$@"
