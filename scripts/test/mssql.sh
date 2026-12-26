#!/usr/bin/env bash
# The tests that need a real SQL Server, on a throwaway one in Docker. CI's mssql job runs this same script.
#
#   scripts/test/mssql.sh                 every such test
#   scripts/test/mssql.sh -run ExecuteAs  the arguments go to `go test`
#   scripts/test/mssql.sh -update         write the seed's hashes, the views' text and their manifest after a meant change
#
# The server listens on 127.0.0.1 only, under a password made here, and is removed at the end. It needs about 2 GB of
# memory. Starting it accepts Microsoft's licence for the Developer edition, which is for development and test only.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."

IMAGE="mcr.microsoft.com/mssql/server:2022-latest@sha256:4402d880dd4c34bfa7d8705e56a86cd6c88da80a1f6bbbe741f999e76264a090"
PACKAGES=(./internal/mssqltest/ ./internal/digiviews/ ./internal/provision/) # add a package here when its tests call mssqltest.New
if [ "${1:-}" = -update ]; then PACKAGES=(./internal/mssqltest/ ./internal/digiviews/); fi # the others do not know the flag

MSSQL_TEST_PASSWORD="Aa1!$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')"
export MSSQL_TEST_PASSWORD
id=$(MSSQL_SA_PASSWORD="$MSSQL_TEST_PASSWORD" docker run -d --rm -p 127.0.0.1::1433 --memory 2560m \
  -e ACCEPT_EULA=Y -e MSSQL_PID=Developer -e MSSQL_MEMORY_LIMIT_MB=1536 -e MSSQL_SA_PASSWORD "$IMAGE")
trap 'docker rm -f "$id" >/dev/null 2>&1 || true' EXIT
MSSQL_TEST_PORT=$(docker port "$id" 1433/tcp | head -n1 | sed 's/.*://')
export MSSQL_TEST_PORT

for i in $(seq 90); do
  if docker exec -e SQLCMDPASSWORD="$MSSQL_TEST_PASSWORD" "$id" /opt/mssql-tools18/bin/sqlcmd \
    -C -S 127.0.0.1 -U sa -l 2 -b -Q "SELECT 1" >/dev/null 2>&1; then break; fi
  if [ "$i" = 90 ]; then echo "SQL Server did not answer in time:"; docker logs --tail 40 "$id"; exit 1; fi
  sleep 1
done

go test -count=1 -timeout 3m -v "${PACKAGES[@]}" "$@"
