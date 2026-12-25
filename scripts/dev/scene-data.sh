#!/bin/bash
# scene-data.sh — fill a throwaway ClickHouse server with the tables scenes ask for.
#
# A scene names what it needs under `requires:` and is skipped where that is
# missing, so on an empty server a tour passes over many of its scenes without
# saying that anything went unchecked. This makes what they name:
#
#   planes   default.planes_mercator and default.planes_mercator_sample100: two
#            days of generated flights over the Alps, the same on every run. The
#            columns and their encoding are those of ClickHouse's public ADS-B
#            demo; every flight in it is made up, under the operator and
#            aircraft names the scenes click on.
#   anchor   anchor.facts, by the package's own seed_facts.sh
#   facts    boxer.facts, provisioned and filled from doc/explanation
#   lading   boxer.fssnap with the mounts boxer-doc and lading-src
#   audio    the mount tally-audio: three generated recordings (needs ffmpeg)
#
# What it cannot make is a durable host, so scenes that require one are skipped
# all the same. The scenes under doc/trials ask for data of their own.
#
# It drops and replaces tables by name. So it runs only against a server that
# scripts/ci/clickhouse_server.sh started, which it knows by the empty database
# that script leaves there, and refuses any other.
#
# Usage:
#   scripts/ci/clickhouse_server.sh start DIR 18123 19009
#   export CLICKHOUSE_URL=http://127.0.0.1:18123/
#   scripts/dev/scene-data.sh                # everything
#   scripts/dev/scene-data.sh planes anchor  # some of it
#   scripts/dev/scene.sh apps/play/scenes
#
# SCENEDATA_OUT is the working directory, default tmp/scene-data.
set -euo pipefail
here=$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")
root=$(cd "$here/../.." && pwd)
# shellcheck source=/dev/null
source "$here/go-build-env.sh"
out="${SCENEDATA_OUT:-$root/tmp/scene-data}"
url="${CLICKHOUSE_ENDPOINT:-${CLICKHOUSE_URL:-}}"
all=(planes anchor facts lading audio)
marker=boxer_throwaway_server

log() { printf 'scene-data: %s\n' "$*" >&2; }
die() { log "$*"; exit 1; }
ch() { curl -sS --fail-with-body "$url/" --data-binary "$1"; }

[ -n "$url" ] || die "set CLICKHOUSE_URL to the throwaway server's address; there is no default, since the tables are replaced"
url="${url%/}"
export CLICKHOUSE_URL="$url/" CLICKHOUSE_ENDPOINT="$url/"
found=$(ch "SELECT count() FROM system.databases WHERE name = '$marker'") || die "no answer from $url: $found"
[ "$found" = 1 ] || die "$url was not started by scripts/ci/clickhouse_server.sh (it has no database $marker), and this replaces tables; not touching it"

want=("$@")
[ $# -gt 0 ] || want=("${all[@]}")
for w in "${want[@]}"; do
	[[ " ${all[*]} " == *" $w "* ]] || die "unknown part $w (one of: ${all[*]})"
done
wanted() { [[ " ${want[*]} " == *" $1 "* ]]; }
mkdir -p "$out"

# seed_planes generates the flights in the server, from hashes of row numbers.
# An aircraft flies four straight legs in the two days, each between two points
# of the box the map scenes look at, with a position every few seconds. Traffic
# follows the hour of the day, and one five-minute stretch has a burst, which is
# what the anomaly scenes find.
seed_planes() {
	ch "DROP TABLE IF EXISTS default.planes_mercator" >/dev/null
	ch "CREATE TABLE default.planes_mercator
	(
		mercator_x UInt32 MATERIALIZED 0xFFFFFFFF * ((lon + 180) / 360),
		mercator_y UInt32 MATERIALIZED 0xFFFFFFFF * (1 / 2 - log(tan((lat + 90) / 360 * pi())) / 2 / pi()),
		time DateTime64(3),
		date Date MATERIALIZED toDate(time),
		icao String,
		r String,
		t LowCardinality(String),
		ownOp LowCardinality(String),
		\`desc\` LowCardinality(String),
		lat Float64,
		lon Float64,
		altitude Int32,
		ground_speed Float32,
		track_degrees Float32
	)
	ENGINE = MergeTree ORDER BY (mortonEncode(mercator_x, mercator_y), time)" >/dev/null
	ch "INSERT INTO default.planes_mercator (time, icao, r, t, ownOp, \`desc\`, lat, lon, altitude, ground_speed, track_degrees)
	WITH
		[('A320','AIRBUS A-320',38000),('B738','BOEING 737-800',38000),('A21N','AIRBUS A-321neo',37000),
		 ('A20N','AIRBUS A-320neo',38000),('B38M','BOEING 737 MAX 8',39000),('BCS3','BOMBARDIER BD-500 CSeries CS300',37000),
		 ('A319','AIRBUS A-319',36000),('E190','EMBRAER ERJ-190-100',36000),('A333','AIRBUS A-330-300',40000),
		 ('B77W','BOEING 777-300ER',39000),('C172','CESSNA 172 Skyhawk',6000),('PC12','PILATUS PC-12',24000),
		 ('GLF6','GULFSTREAM G650',45000),('','',30000)] AS types,
		['DELTA AIR LINES INC','UNITED AIRLINES INC','DELTA AIR LINES INC','FEDERAL EXPRESS CORP',
		 'EXAMPLE LEASING CO TRUSTEE','NORTHERN AIRLINES EXAMPLE LLC'] AS big,
		aircraft AS (
			SELECT number AS n,
				cityHash64(n, 'type') AS h,
				-- squared, so the first types are the common ones
				types[1 + toUInt32(14 * pow(h % 10000 / 10000, 1.7))] AS ty,
				lower(leftPad(hex(toUInt32(0x380000 + n * 97)), 6, '0')) AS icao,
				-- one registration sorts first among the A320s: a card the kanban scene clicks
				if(n = (SELECT min(number) FROM numbers(1400)
				        WHERE types[1 + toUInt32(14 * pow(cityHash64(number, 'type') % 10000 / 10000, 1.7))].1 = 'A320'),
				   '4X-ABG',
				   concat(['D-A','F-G','HB-J','I-B','OE-L'][1 + n % 5], char(65 + intDiv(n, 676) % 26), char(65 + intDiv(n, 26) % 26), char(65 + n % 26))) AS reg,
				-- the register of owners covers a third of the aircraft
				multiIf(n % 3 != 0, '',
					h % 10 < 6, big[1 + h % 6],
					concat(['MERIDIAN','HARBOUR','SUMMIT','LANTERN','ORCHARD','GRANITE'][1 + n % 6], ' AIR CHARTER ', toString(1 + intDiv(n, 9) % 20), ' LLC')) AS op
			FROM numbers(1400)
		),
		legs AS (
			SELECT *, arrayJoin(range(4)) AS leg,
				cityHash64(n, leg, 'leg') AS l,
				-- two of these add up to a day with a morning and an evening
				toDateTime64('2026-01-05 00:00:00', 3, 'UTC')
					+ toIntervalSecond(86400 * intDiv(leg, 2)
						+ toUInt32(3600 * (5 + 9 * (l % 1000 / 1000) + 8 * (intDiv(l, 1000) % 1000 / 1000)))) AS start,
				600 + intDiv(l, 7) % 2400 AS seconds,
				45.6 + 3.3 * (intDiv(l, 11) % 1000 / 1000) AS lat0, 45.6 + 3.3 * (intDiv(l, 13) % 1000 / 1000) AS lat1,
				5.6 + 6.3 * (intDiv(l, 17) % 1000 / 1000) AS lon0, 5.6 + 6.3 * (intDiv(l, 19) % 1000 / 1000) AS lon1
			FROM aircraft
		)
	SELECT
		start + toIntervalMillisecond(toUInt32(1000 * seconds * f)) AS time,
		icao, reg, ty.1, op, ty.2,
		lat0 + (lat1 - lat0) * f, lon0 + (lon1 - lon0) * f,
		-- climb, cruise, descent; a little under a tenth stay on the ground
		if(l % 11 = 0, 0, toInt32(ty.3 * (0.6 + 0.4 * (l % 97 / 97)) * least(1, 5 * f, 5 * (1 - f)))) AS alt,
		if(l % 11 = 0, 8, 140 + 460 * least(1, alt / 38000) * (0.85 + 0.15 * (l % 89 / 89))),
		toFloat32(modulo(degrees(atan2(lon1 - lon0, lat1 - lat0)) + 360, 360))
	FROM legs ARRAY JOIN arrayMap(i -> i / 250, range(250)) AS f" >/dev/null
	# The burst: a tenth of the aircraft, seen many times within five minutes.
	ch "INSERT INTO default.planes_mercator (time, icao, r, t, ownOp, \`desc\`, lat, lon, altitude, ground_speed, track_degrees)
	SELECT toDateTime64('2026-01-05 13:05:00', 3, 'UTC') + toIntervalMillisecond(cityHash64(icao, k) % 300000),
		icao, any(r), any(t), any(ownOp), any(\`desc\`), 47.4 + cityHash64(icao, k) % 100 / 400, 8.5 + cityHash64(k, icao) % 100 / 400,
		9000, 240, 90
	FROM default.planes_mercator ARRAY JOIN range(160) AS k
	WHERE cityHash64(icao) % 10 = 0 AND altitude > 0
	GROUP BY icao, k" >/dev/null
	ch "CREATE OR REPLACE TABLE default.planes_mercator_sample100 AS default.planes_mercator" >/dev/null
	ch "INSERT INTO default.planes_mercator_sample100 (time, icao, r, t, ownOp, \`desc\`, lat, lon, altitude, ground_speed, track_degrees)
	SELECT time, icao, r, t, ownOp, \`desc\`, lat, lon, altitude, ground_speed, track_degrees
	FROM default.planes_mercator WHERE cityHash64(icao, time, lat) % 100 = 0" >/dev/null
	log "planes: $(ch "SELECT count() FROM default.planes_mercator") positions, $(ch "SELECT count() FROM default.planes_mercator_sample100") in the sample"
}

seed_anchor() {
	bash "$root/public/semistructured/leeway/anchor/seed_facts.sh" >"$out/anchor.log" 2>&1 || die "anchor failed: see $out/anchor.log"
	log "anchor: $(ch "SELECT count() FROM anchor.facts") rows"
}

boxer() { "$out/boxer" --logFormat=console --logLevel=warn "$@"; }

# The store parts share boxer's DDL, so they run one after another.
seed_store() {
	# shellcheck disable=SC2086 # deliberate word splitting of the flag list
	(cd "$root" && CGO_ENABLED=0 go build $BOXER_GO_FLAGS -tags "$BOXER_GO_TAGS" -o "$out/boxer" ./public/app)
	if wanted facts; then
		boxer schema apply --create >"$out/facts.log" 2>&1 || true
		boxer markdown ingest "$root/doc/explanation" >>"$out/facts.log" 2>&1 || die "facts failed: see $out/facts.log"
		log "facts: $(ch "SELECT count() FROM boxer.facts") rows"
	fi
	# The mount ids are those of lading-demo.sh and tally-audio-scene.sh, which
	# say what is in them.
	if wanted lading; then
		boxer fs snapshot --mount 0x3BFE363BCF148002 --name boxer-doc --ttl-days 7 "$root/doc" >"$out/lading.log" 2>&1 &&
			boxer fs snapshot --mount 0x3BFE363BCF148003 --name lading-src --ttl-days 7 "$root/public/fs/lading" >>"$out/lading.log" 2>&1 ||
			die "lading failed: see $out/lading.log"
		log "lading: the mounts boxer-doc and lading-src"
	fi
	if wanted audio; then
		TALLYAUDIO_OUT="$out/audio" bash "$here/tally-audio-scene.sh" --fixture-only >"$out/audio.log" 2>&1 || die "audio failed: see $out/audio.log"
		log "audio: the mount tally-audio"
	fi
}

pids=()
if wanted planes; then seed_planes & pids+=($!); fi
if wanted anchor; then seed_anchor & pids+=($!); fi
if wanted facts || wanted lading || wanted audio; then seed_store & pids+=($!); fi
failed=0
for p in "${pids[@]}"; do wait "$p" || failed=1; done
[ "$failed" = 0 ] || die "not everything was made; the messages above say what"
