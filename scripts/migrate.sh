#!/bin/bash
set -e

PROJECT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$PROJECT_ROOT"

if [ -f .env ]; then
    # 将本地配置导出给 Go 命令，不在终端打印连接参数。
    set -a
    source ./.env
    set +a
fi

case "$1" in
    create)
        if [ "$#" -ne 2 ] || [[ ! "$2" =~ ^[a-z][a-z0-9_]*$ ]]; then
            echo "Usage: $0 create <migration_name_in_snake_case>" >&2
            exit 1
        fi
        if ! command -v migrate >/dev/null; then
            echo "Install the file generator with: go install github.com/golang-migrate/migrate/v4/cmd/migrate@v4.19.1" >&2
            exit 1
        fi

        exec migrate create -ext sql -dir "${MIGRATIONS_DIR:-migrations/versioned}" -seq -digits 6 "$2"
        ;;
    up|down|version|force|goto)
        if [ -n "$MIGRATIONS_DIR" ]; then
            echo "MIGRATIONS_DIR overrides are supported only for create." >&2
            exit 1
        fi

        exec go run -tags sqlite_fts5 ./cmd/migrate "$@"
        ;;
    *)
        echo "Usage: $0 {up|down [steps]|create <name>|version|force <version>|goto <version>}" >&2
        exit 1
        ;;
esac
