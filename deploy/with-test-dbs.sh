#!/usr/bin/env bash
# `with-test-dbs.sh COMMAND…`: runs the command with an empty FalkorDB and
# Typesense of its own, started on this machine and removed afterwards, so the
# tests never touch the stack's databases, which hold live boards.

# make points Docker at the stack's host; the tests' databases belong here.
unset DOCKER_CONTEXT

compose=$(dirname "$0")/docker-compose.yml
image() { sed -n "s|^ *image: \($1/.*\)|\1|p" "$compose"; }

name=backpack-test-$$
falkordb=$name-falkordb
typesense=$name-typesense
key=throwaway
trap 'docker rm -fv "$falkordb" "$typesense" >/dev/null 2>&1' EXIT

# The volume keeps the downloaded search model between runs, and nothing else.
docker run -d --rm --name "$falkordb" -p 127.0.0.1::6379 "$(image falkordb)" >/dev/null &&
	docker run -d --rm --name "$typesense" -p 127.0.0.1::8108 \
		-v backpack-test-models:/tmp/models \
		-e TYPESENSE_DATA_DIR=/tmp -e TYPESENSE_API_KEY=$key "$(image typesense)" >/dev/null ||
	exit 1
falkordb_addr=$(docker port "$falkordb" 6379)
typesense_addr=$(docker port "$typesense" 8108)

ready() {
	[ "$(docker exec "$falkordb" redis-cli ping 2>/dev/null)" = PONG ] &&
		curl -fs "http://$typesense_addr/health" >/dev/null
}
tries=60
until ready; do
	if [ $((tries -= 1)) -eq 0 ]; then
		echo "The test databases did not start on the Docker context '$(docker context show)'."
		echo "  The tests need Docker running on this machine."
		exit 1
	fi
	sleep 0.5
done

# A collection created while another is still loading the search model gets no
# embedder, and test packages run in parallel. Creating one first loads it.
curl -fsS -X POST "http://$typesense_addr/collections" -H "X-TYPESENSE-API-KEY: $key" \
	-d '{"name":"test_warm","fields":[{"name":"t","type":"string"},{"name":"e","type":"float[]","embed":{"from":["t"],"model_config":{"model_name":"ts/all-MiniLM-L12-v2"}}}]}' >/dev/null ||
	{ echo "The test Typesense could not load its search model."; exit 1; }

BACKPACK_TEST_FALKORDB=falkor://$falkordb_addr \
	BACKPACK_TEST_TYPESENSE=http://$typesense_addr \
	BACKPACK_TEST_TYPESENSE_KEY=$key \
	"$@"
