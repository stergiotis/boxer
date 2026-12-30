---
type: how-to
audience: engineer with a specific task
status: stable
reviewed-by: "p@stergiotis"
reviewed-date: 2026-06-27
---

# How to render the ADS-B map in the `play` app

The `play` app's **Map** tab ([ADR-0096](../adr/0096-play-geo-raster-map-panel.md))
renders a geo-raster: points are binned into a pixel grid and coloured *inside
ClickHouse*, then drawn on a slippy map
([portolan](../adr/0204-leaflet-map-core-port.md)) that re-queries as you pan
and zoom. This recipe reproduces the
canonical case — aircraft density over London, the
[adsb.exposed](https://clickhouse.com/blog/interactive-visualization-analytics-adsb-flight-data-with-clickhouse) technique — end to
end.

The panel code ships with boxer; what it needs is a **ClickHouse HTTP server**
and a **table in the adsb schema** (`mercator_x` / `mercator_y` / `altitude` /
`ground_speed`), neither of which is in the repo. The steps below supply both.

Verified end to end 2026-06-24: a local clickhouse-server (26.5) reading the
upstream adsb.exposed corpus via `remoteSecure`, rendering a London raster
(the Heathrow hub and airways) in the Map tab.

## Prerequisites

- A local **clickhouse-server** reachable over HTTP. `play` speaks the HTTP
  protocol; `clickhouse-local` (used elsewhere in boxer) does not serve HTTP, so
  you need the server binary (`clickhouse server`).
- **Network access** to the upstream adsb.exposed instance — the ingest pulls
  from it.
- The **adsb connection string** (below).

## The data source

The upstream adsb.exposed demo exposes its corpus over ClickHouse's native
protocol. Read it with `remoteSecure(...)`:

```
remoteSecure('<adsb-host>:9440', default.planes_mercator_sample100, 'website', '')
```

User `website`, empty password. `<adsb-host>` is the upstream demo's published
endpoint; [`apps/play/play_map.go`](../../apps/play/play_map.go) elides the
literal because it is third-party infrastructure, so take the value from the
adsb.exposed source and keep it in your shell — not in a committed file.

Three things make a naive attempt fail:

1. **Use the native protocol (`remoteSecure`, port 9440), not HTTPS.** The bare
   HTTPS endpoint relies on the demo's sticky-hostname routing and otherwise
   times out.
2. **The `website` user caps results at 1,048,576 rows.** A whole dense region
   exceeds it (`TOO_MANY_ROWS_OR_BYTES`); sample or window it (Step 2).
3. **A `VIEW` over `remoteSecure` blocks predicate push-down** — it scans the
   full corpus and times out. Query `remoteSecure(...)` directly, or ingest into
   a real local table. This recipe does the latter: the panel re-aggregates on
   every settled viewport, so a local table is what makes pan/zoom fast.

### Alternative — point play at the public instance

Play can also read the demo's HTTPS endpoint directly, with no local server:
set `CLICKHOUSE_ENDPOINT` to the endpoint and `CLICKHOUSE_USER=website`. That user
is `readonly=1`; play learns this from the first refused run and sends its
runs without the settings such a user refuses, and the endpoint label reads
"read-only user, runs unstamped"
([ADR-0181](../adr/0181-leeway-dql-authoring-surface.md) Update 2026-10-01).
Checked once on 2026-10-01 with a world view of `planes_mercator_sample100`.
Every settled view re-aggregates the remote table and items 1 and 2 above
still apply, so keep to the sampled tables; the local table below is what
makes pan and zoom fast.

## Step 1 — start a local ClickHouse server

Serves HTTP on `:8123` by default, which is also `play`'s default
`CLICKHOUSE_ENDPOINT`:

```sh
clickhouse server          # from a scratch working directory, or use your own server
curl -s http://localhost:8123/ping     # -> Ok.
```

## Step 2 — ingest a region into a local table

```sh
CH='curl -sS http://localhost:8123/'

$CH --data "CREATE OR REPLACE TABLE default.local_planes
  (mercator_x UInt32, mercator_y UInt32, altitude Int32, ground_speed Float32)
  ENGINE = MergeTree ORDER BY (mercator_x, mercator_y)"

$CH --data "
INSERT INTO default.local_planes
SELECT mercator_x, mercator_y, altitude, ground_speed
FROM remoteSecure('<adsb-host>:9440', default.planes_mercator_sample100, 'website', '')
WHERE mercator_x >= toUInt32(4294967295*(-0.7+180)/360) AND mercator_x < toUInt32(4294967295*(0.4+180)/360)
  AND mercator_y >= toUInt32(4294967295*(0.5-log(tan((51.85+90)/360*pi()))/2/pi()))
  AND mercator_y <  toUInt32(4294967295*(0.5-log(tan((51.10+90)/360*pi()))/2/pi()))
  AND rand() % 2 = 0"

$CH --data "SELECT count() FROM default.local_planes"
```

This is a London box (`lon ∈ [-0.7, 0.4]`, `lat ∈ [51.10, 51.85]`), a one-time
pull of roughly a minute or two. Notes:

- The `WHERE` is the Web-Mercator projection **the upstream corpus** uses
  (`x = 0xFFFFFFFF·(lon+180)/360`; `y = 0xFFFFFFFF·(½ − ln(tan((lat+90)/360·π))/2π)`),
  and `y` is inverted, so the northern latitude is the lower bound. Keep this
  constant: the predicate is evaluated against the remote's `MATERIALIZED`
  columns. Since the ADR-0096 2026-07-28 Update the panel itself projects with a
  world span of `2^32` instead, so `local_planes` — which copies the remote's
  coordinates verbatim rather than recomputing them — reads back up to one
  mercator unit off. That is far below one raster pixel until the viewport is a
  couple of centimetres wide, so it does not affect this recipe. A table that
  recomputes on `INSERT` (as `apps/play/demo/adsb/setup.sql` does) has no offset
  at all.
- `rand() % 2 = 0` halves the transferred rows to stay under the 1,048,576 cap
  **with even spatial coverage** — a bare `LIMIT` would bias the sample, since
  the corpus is Morton-ordered. A time window (`AND time >= '<date>'`) is an
  alternative that also pushes down.
- Widen or move the box freely; just keep the post-filter count under the cap.

## Step 3 — launch `play` at the local table

From the repo root:

```sh
CLICKHOUSE_ENDPOINT=http://localhost:8123/ \
BOXER_PLAY_MAP_TABLE=local_planes \
BOXER_PLAY_MAP_CENTER=51.5,-0.15 \
BOXER_PLAY_MAP_ZOOM=10 \
BOXER_PLAY_MAP_SIZE=860x460 \
bash rust/imzero2/hmi.sh --launch play
```

Open the **Map** tab. The init view is pinned to London at zoom 10 because the
default zoom-4 continental view is too heavy to aggregate. The
`BOXER_PLAY_MAP_*` knobs set only the initial table and view; sampling,
opacity, and the basemap toggle are interactive controls.

## Verify without the GUI

The gated live test runs the panel's real query + Arrow→RGBA path and writes a
PNG you can eyeball:

```sh
PLAY_MAP_LIVE_URL=http://localhost:8123 \
PLAY_MAP_LIVE_TABLE=local_planes \
PLAY_MAP_LIVE_PNG=/tmp/london.png \
go test -tags="$(cat ./tags)" ./apps/play/ -run TestMapRasterLive -v -timeout 60s
```

## Optional — OpenStreetMap basemap

Uncheck **"no basemap"** in the Map controls to draw the raster over OSM tiles
(the default source), and lower **opacity** to about 0.5–0.7 so the map reads
through. Two caveats:

- It is **online** — tiles come from `tile.openstreetmap.org` through the
  `basemap` egress destination (ADR-0262), which breaks the offline/airgap
  path; that is why `noTiles` is the default. With no basemap the pane draws
  coarse country outlines under the raster instead.
- The basemap shows in headless PNG captures (tiles are painter images since
  ADR-0204 M4), but whether the SVG export embeds them is still open (ADR-0204
  Q3) — check the export before relying on it. There is no env knob for the
  toggle.

A custom XYZ tile server is set with `BOXER_MAP_TILE_URL`
([doc/env-vars.md](../env-vars.md)); setting it also turns the basemap on by
default.

## Notes and limits

- The panel is a first cut ([ADR-0096](../adr/0096-play-geo-raster-map-panel.md)
  §SD10): no hover→info query. Renders are picked per panel (the 2026-07-10
  Update). With **refine** on, a settled view is drawn from `_sample100`,
  then `_sample10`, then the full table, by that naming convention; a level
  slower than about 3 s stops the climb, and Refresh climbs regardless.
- The default render needs `altitude` and `ground_speed`; the **Density**
  render needs only `mercator_x` / `mercator_y`, so any geo-point table with
  those columns works — including a synthetic one, if you only want to
  exercise the panel without the upstream corpus.
- Querying `remoteSecure(...)` directly in the table control also works (no local
  ingest), but each tile is a transatlantic round-trip (~20–40 s); the local
  table avoids that.
