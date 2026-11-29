#!/bin/sh
# One-shot initialisation of the Garage object store used by CoreLog.
# Runs in the garage-init job of deploy/compose/objectstore.yml. It talks to the Garage admin API
# (HTTP, port 3903) with busybox wget, so it needs no Garage CLI and no shared volume.
#
# Idempotent: every step checks the current state first, so the job can run again on every
# "up" without changing anything that already exists. Secrets are read from the environment and
# are never printed.
#
# Required environment: GARAGE_ADMIN_TOKEN, BLOB_S3_BUCKET, BLOB_S3_ACCESS_KEY, BLOB_S3_SECRET_KEY.
# Optional: GARAGE_ADMIN_URL (default http://garage:3903), GARAGE_ZONE (default dc1),
# GARAGE_CAPACITY_BYTES (default 1000000000), GARAGE_KEY_NAME (default corelog-app).

set -eu

ADMIN_URL="${GARAGE_ADMIN_URL:-http://garage:3903}/v2"
ZONE="${GARAGE_ZONE:-dc1}"
CAPACITY="${GARAGE_CAPACITY_BYTES:-1000000000}"
KEY_NAME="${GARAGE_KEY_NAME:-corelog-app}"
TMP="${TMPDIR:-/tmp}/garage-init.$$"
mkdir -p "$TMP"
trap 'rm -rf "$TMP"' EXIT

fail() {
	echo "garage-init: $1" >&2
	exit 1
}

require() {
	eval "value=\${$1:-}"
	[ -n "$value" ] || fail "$1 must be set"
}

# api METHOD PATH [JSON]: prints the response body, fails on HTTP errors. Only GET and POST
# are used; busybox wget has no --method option, so POST is sent with --post-data.
api() {
	method="$1"
	path="$2"
	body="${3:-}"
	if [ "$method" = "POST" ]; then
		wget -q -O - --header "Authorization: Bearer $GARAGE_ADMIN_TOKEN" \
			--header 'Content-Type: application/json' --post-data "$body" "$ADMIN_URL/$path"
	else
		wget -q -O - --header "Authorization: Bearer $GARAGE_ADMIN_TOKEN" "$ADMIN_URL/$path"
	fi
}

# exists PATH: succeeds when the GET request answers 2xx.
exists() {
	wget -q -O /dev/null --header "Authorization: Bearer $GARAGE_ADMIN_TOKEN" "$ADMIN_URL/$1" 2>/dev/null
}

# first_id: the first "id" value of a JSON document read from stdin.
first_id() {
	grep -o '"id": *"[0-9a-f]*"' | head -n 1 | cut -d'"' -f4
}

require GARAGE_ADMIN_TOKEN
require BLOB_S3_BUCKET
require BLOB_S3_ACCESS_KEY
require BLOB_S3_SECRET_KEY

printf '%s' "$BLOB_S3_ACCESS_KEY" | grep -Eq '^GK[0-9a-f]{24}$' ||
	fail "BLOB_S3_ACCESS_KEY must be GK followed by 24 lowercase hex characters"
printf '%s' "$BLOB_S3_SECRET_KEY" | grep -Eq '^[0-9a-f]{64}$' ||
	fail "BLOB_S3_SECRET_KEY must be 64 lowercase hex characters"

echo "garage-init: waiting for the admin API"
attempts=0
until api GET GetClusterStatus >"$TMP/status.json" 2>/dev/null; do
	attempts=$((attempts + 1))
	[ "$attempts" -lt 60 ] || fail "admin API did not answer after 60 attempts"
	sleep 2
done

node_id="$(first_id <"$TMP/status.json")"
[ -n "$node_id" ] || fail "could not read the node id from GetClusterStatus"

# Layout: assign the single node once, then apply the next layout version.
api GET GetClusterLayout >"$TMP/layout.json"
if grep -q "\"id\": *\"$node_id\"" "$TMP/layout.json" && grep -q '"roles"' "$TMP/layout.json"; then
	echo "garage-init: layout already contains this node"
else
	echo "garage-init: assigning the node to zone $ZONE"
	api POST UpdateClusterLayout "{\"roles\":[{\"id\":\"$node_id\",\"zone\":\"$ZONE\",\"capacity\":$CAPACITY,\"tags\":[]}]}" >/dev/null
	version="$(grep -o '"version": *[0-9]*' "$TMP/layout.json" | head -n 1 | grep -o '[0-9]*$')"
	api POST ApplyClusterLayout "{\"version\":$((version + 1))}" >/dev/null
fi

# Bucket.
if exists "GetBucketInfo?globalAlias=$BLOB_S3_BUCKET"; then
	echo "garage-init: bucket $BLOB_S3_BUCKET exists"
else
	echo "garage-init: creating bucket $BLOB_S3_BUCKET"
	api POST CreateBucket "{\"globalAlias\":\"$BLOB_S3_BUCKET\"}" >/dev/null
fi
api GET "GetBucketInfo?globalAlias=$BLOB_S3_BUCKET" >"$TMP/bucket.json"
bucket_id="$(first_id <"$TMP/bucket.json")"
[ -n "$bucket_id" ] || fail "could not read the bucket id"

# Access key: imported with the fixed ID and secret from the environment, so the application
# configuration never changes between runs.
if exists "GetKeyInfo?id=$BLOB_S3_ACCESS_KEY"; then
	echo "garage-init: access key already imported"
else
	echo "garage-init: importing the access key"
	api POST ImportKey "{\"accessKeyId\":\"$BLOB_S3_ACCESS_KEY\",\"secretAccessKey\":\"$BLOB_S3_SECRET_KEY\",\"name\":\"$KEY_NAME\"}" >/dev/null
fi

# Grant the key full access to the bucket. Granting again is harmless.
api POST AllowBucketKey "{\"bucketId\":\"$bucket_id\",\"accessKeyId\":\"$BLOB_S3_ACCESS_KEY\",\"permissions\":{\"read\":true,\"write\":true,\"owner\":true}}" >/dev/null
echo "garage-init: bucket $BLOB_S3_BUCKET is ready for key $BLOB_S3_ACCESS_KEY"
