---
notebook: 1
title: Forty-eight hours of global wind
records:
  basin_steps: {blob: wind.blobs/a655247616b36600462aa50bb1ec8a4f.arrow, of: cb4b77d745b71c1b6a3239302fc91649, sent: f338ad5478722d5e83bd87cbbbd26f08, at: "2026-12-27T18:33:03Z"}
  chart_steps: {blob: wind.blobs/34678b5e03582e70d39f23d23f32f19f.arrow, of: 18250519f8f1701600d6ef10894e5470, sent: ff9f3b51fd08b0083bcb6f6d1a800cff, at: "2026-12-27T18:33:03Z"}
  basins: {blob: wind.blobs/13745cebbd5a445c2aeb4c2e8cd84086.arrow, of: da6299f8fd2e06a2bfd92289c5e584e5, sent: 9cadd375437e835e4ad27322e3b81f1e, at: "2026-12-27T18:33:03Z"}
  storm_places: {blob: wind.blobs/3f49eb0db712b80220ea7c39c286aeb1.arrow, of: a18c03a464dd9e0f2e3998a6d889962f, sent: e8d56cb1177c2ef2e5ef16986bb3967d, at: "2026-12-27T18:33:03Z"}
  latitude_bands: {blob: wind.blobs/88c521801ce2422467e5024e18802828.arrow, of: 290f3606f8df248c0c4b794190314d0b, sent: 6309579307f379b134ce4f80ba4faf6f, at: "2026-12-27T18:33:03Z"}
  storm_windows: {blob: wind.blobs/e000337f7ae4e1c8f979c73ac8f8d2e8.arrow, of: 7704a81c56b50f027027cad440c059d0, sent: 4a1ebe2c11dbe116e435bb161e60d53c, at: "2026-12-27T18:33:03Z"}
  totals: {blob: wind.blobs/5ac4d20281974a06f6c074cc5553f28a.arrow, of: 0d7c32367590bad09f6c68c5da3f0796, sent: e22cc837f135914797cee068c0ddae83, at: "2026-12-27T18:33:04Z"}
---

# Forty-eight hours of global wind

This report reads the NOAA Global Forecast System (GFS) 10 m wind forecast
for the run of 2026-10-07 00 UTC: [17](val:totals.steps) steps three hours
apart on a 1° global grid, [1107720](val:totals.rows) wind vectors in all (the same
forecast drawn as particles in *Wind forecast in play*).

Over those two days, the strongest wind on Earth reaches
[40.1 m/s](val:totals.peak_ms "gloss/velocity;unit=mps")
([78.0 kn](val:totals.peak_ms "gloss/velocity;unit=mps;show=kn")) in the Western
Pacific tropics, while a system in the Gulf of Mexico climbs from
[13.9 m/s](val:totals.gulf_start_ms "gloss/velocity;unit=mps") to
[34.9 m/s](val:totals.gulf_peak_ms "gloss/velocity;unit=mps")
([67.9 kn](val:totals.gulf_peak_ms "gloss/velocity;unit=mps;show=kn")) and an autumn
cyclone races northeast from Japan across the International Date Line into
the Bering Sea.

## Two days, five basins

At hour zero, the North Pacific cyclone off Japan is the strongest storm on
the map at [35.1 m/s](val:totals.npac_start_ms "gloss/velocity;unit=mps") and slowly
weakens as it tracks poleward. In the second half of the forecast, two
compact tropical systems — one east of the Marianas and one in the Gulf of
Mexico — overtake it and cross hurricane force (32.7 m/s). Meanwhile, the
North Atlantic peaks at [26.0 m/s](val:totals.natl_peak_ms "gloss/velocity;unit=mps")
off southern Greenland (Cape Farewell), and the Southern Ocean stays windy
throughout.

```sql chart
WITH chart_opts AS (SELECT 'line' AS mark, 'peak 10 m wind (m/s)' AS y_title, 0 AS y_min),
     cell_opts AS (SELECT 'Peak 10 m wind speed every three hours across five ocean basins.' AS caption, 280 AS height)
SELECT t AS x, basin AS series, peak_ms FROM chart_steps
```

## Where the peaks are

Each mark below is either a basin's 48-hour peak position or a 12-hour
waypoint of the North Pacific cyclone as it moves from east of Japan across
the Date Line into the Bering Sea. Hover a mark to read its coordinates.

```sql points
WITH cell_opts AS (SELECT 'Regional wind peaks and 12-hour waypoints of the North Pacific cyclone.' AS caption, 380 AS height)
SELECT lat, lon, label FROM storm_places
```

## Broad belts versus compact storms

Peak speed and typical wind tell opposite stories. The Southern Ocean carries
the highest median ([10.3 m/s](val:totals.so_median_ms "gloss/velocity;unit=mps"))
and accounts for [62.4%](val:totals.so_gale_share "gloss/percent;unit=share") of
all gale-force grid-hours across these six basins, yet peaks at
[26.4 m/s](val:totals.so_peak_ms "gloss/velocity;unit=mps"). The Gulf of Mexico and
Western Pacific tropics have calm medians
([4.2 m/s](val:totals.gulf_median_ms "gloss/velocity;unit=mps") and
[6.3 m/s](val:totals.wpac_median_ms "gloss/velocity;unit=mps")), yet hold the two
fiercest peaks on Earth inside compact tropical cores.

```sql chart
WITH chart_opts AS (SELECT 'scatter' AS mark, '95th-percentile wind (m/s)' AS x_title, 'peak wind (m/s)' AS y_title, 'none' AS legend, 0 AS y_min),
     cell_opts AS (SELECT 'Typical strong winds (p95) against the 48-hour peak in each basin; hover a point for details.' AS caption, 280 AS height)
SELECT p95_ms AS x, peak_ms AS peak, basin AS label, tip FROM basins
```

```sql table
WITH cell_opts AS (SELECT 'median,p95,peak' AS heat, 0 AS heat_min, 42 AS heat_max, 'Six ocean basins across all 17 forecast steps.' AS caption)
SELECT basin,
       median_ms AS "median@gloss/velocity;unit=mps",
       p95_ms AS "p95@gloss/velocity;unit=mps",
       peak_ms AS "peak@gloss/velocity;unit=mps",
       gale_share AS "gale@gloss/percent;unit=share",
       peak_at AS "peak time",
       where_text AS "peak position"
FROM basins
```

## Latitude bands

Across the whole globe, wind is asymmetric between hemispheres. Between
30°S and 60°S, median 10 m wind is
[9.6 m/s](val:totals.south_mid_p50 "gloss/velocity;unit=mps") — more than double
the Northern mid-latitudes
([4.7 m/s](val:totals.north_mid_p50 "gloss/velocity;unit=mps")) — because the
Southern Ocean circles the Earth with almost no continental friction. The
tropics (30°S to 30°N) are calmest at the 95th percentile
([9.7 m/s](val:totals.tropics_p95 "gloss/velocity;unit=mps")) outside isolated
cyclones.

```sql dist
WITH cell_opts AS (SELECT '10 m wind speed quantiles (p05, p25, p50, p75, p95) by latitude band, in m/s.' AS caption, 300 AS height)
SELECT series, n, ps, qs, estimator FROM latitude_bands
```

## Storm-force windows

Beaufort 10 storm force begins at 24.5 m/s and Beaufort 12 hurricane force
at 32.7 m/s. The bars below mark the 3-hour forecast windows in which each
basin crosses those thresholds.

```sql marks
WITH cell_opts AS (SELECT 'Forecast windows at storm force (≥ 24.5 m/s) and hurricane force (≥ 32.7 m/s).' AS caption)
SELECT begins AS _tl_time, ends AS _tl_time_end, label AS _tl_label FROM storm_windows
```

## How this was made

`boxer grib vectorfield` decodes the committed NOAA GFS file
(`gfs-10m-wind-2026100700.grib2`, US Government public domain) into a
ClickHouse table `gfs_wind (t, lat, lon, u, v)`. The queries below ran once
against all 1,107,720 rows; only their small aggregated results are stored
beside this text, so the notebook opens offline in a desktop window or
browser tab and every figure above links back to the statement that made it.

```sql
SELECT t, basin,
       round(max(speed), 2) AS peak_ms,
       round(quantileExact(0.5)(speed), 2) AS median_ms,
       argMax(lat, speed) AS peak_lat,
       argMax(lon_w, speed) AS peak_lon,
       countIf(speed >= 17.2) AS gale_cells,
       countIf(speed >= 24.5) AS storm_cells,
       countIf(speed >= 32.7) AS hurricane_cells
FROM (
  SELECT t, lat,
         if(lon > 180, lon - 360, lon) AS lon_w,
         hypot(toFloat64(u), toFloat64(v)) AS speed,
         multiIf(
           lat >= 5 AND lat <= 30 AND lon >= 120 AND lon <= 175, 'Western Pacific',
           lat > 30 AND lat <= 65 AND lon >= 140 AND lon <= 220, 'North Pacific',
           lat >= 15 AND lat <= 32 AND lon >= 260 AND lon <= 285, 'Gulf & Caribbean',
           lat >= 10 AND lat <= 30 AND lon >= 225 AND lon < 260, 'Eastern Pacific',
           lat >= 35 AND lat <= 70 AND lon >= 285, 'North Atlantic',
           lat >= -65 AND lat <= -40, 'Southern Ocean',
           ''
         ) AS basin
  FROM gfs_wind
)
WHERE basin != ''
GROUP BY t, basin
ORDER BY t, basin
```

^basin-steps

```sql
SELECT t, basin, peak_ms
FROM basin_steps
WHERE basin != 'Eastern Pacific'
ORDER BY t, basin
```

^chart-steps

```sql
SELECT basin,
       round(quantileExact(0.5)(speed), 2) AS median_ms,
       round(quantileExact(0.95)(speed), 2) AS p95_ms,
       round(max(speed), 2) AS peak_ms,
       round(countIf(speed >= 17.2) / count(), 4) AS gale_share,
       countIf(speed >= 17.2) AS gale_cells,
       argMax(t, speed) AS peak_at,
       argMax(lat, speed) AS peak_lat,
       argMax(lon_w, speed) AS peak_lon,
       concat(
         toString(abs(toInt32(argMax(lat, speed)))), if(argMax(lat, speed) >= 0, '°N, ', '°S, '),
         toString(abs(toInt32(argMax(lon_w, speed)))), if(argMax(lon_w, speed) >= 0, '°E', '°W')
       ) AS where_text,
       concat(
         'median ', toString(round(quantileExact(0.5)(speed), 1)), ' m/s\n',
         'gale share ', toString(round(100 * countIf(speed >= 17.2) / count(), 1)), '%\n',
         'peak ', toString(abs(toInt32(argMax(lat, speed)))), if(argMax(lat, speed) >= 0, '°N ', '°S '),
         toString(abs(toInt32(argMax(lon_w, speed)))), if(argMax(lon_w, speed) >= 0, '°E', '°W')
       ) AS tip
FROM (
  SELECT t, lat,
         if(lon > 180, lon - 360, lon) AS lon_w,
         hypot(toFloat64(u), toFloat64(v)) AS speed,
         multiIf(
           lat >= 5 AND lat <= 30 AND lon >= 120 AND lon <= 175, 'Western Pacific',
           lat > 30 AND lat <= 65 AND lon >= 140 AND lon <= 220, 'North Pacific',
           lat >= 15 AND lat <= 32 AND lon >= 260 AND lon <= 285, 'Gulf & Caribbean',
           lat >= 10 AND lat <= 30 AND lon >= 225 AND lon < 260, 'Eastern Pacific',
           lat >= 35 AND lat <= 70 AND lon >= 285, 'North Atlantic',
           lat >= -65 AND lat <= -40, 'Southern Ocean',
           ''
         ) AS basin
  FROM gfs_wind
)
WHERE basin != ''
GROUP BY basin
ORDER BY peak_ms DESC
```

^basins

```sql
SELECT peak_lat AS lat, peak_lon AS lon,
       concat(
         multiIf(
           basin = 'Western Pacific', 'W. Pacific',
           basin = 'North Pacific', 'N. Pacific +0h',
           basin = 'Gulf & Caribbean', 'Gulf',
           basin = 'Eastern Pacific', 'E. Pacific',
           basin = 'North Atlantic', 'N. Atlantic',
           basin = 'Southern Ocean', 'S. Ocean',
           basin
         ),
         ' ', toString(round(peak_ms, 1)), ' m/s'
       ) AS label
FROM basins
UNION ALL
SELECT peak_lat AS lat, peak_lon AS lon,
       concat('N. Pacific +', toString(dateDiff('hour', toDateTime64('2026-10-07 00:00:00', 3, 'UTC'), t)), 'h ', toString(round(peak_ms, 1)), ' m/s') AS label
FROM basin_steps
WHERE basin = 'North Pacific'
  AND dateDiff('hour', toDateTime64('2026-10-07 00:00:00', 3, 'UTC'), t) IN (12, 24, 36)
ORDER BY label
```

^storm-places

```sql
SELECT series, count() AS n,
       [0.05, 0.25, 0.5, 0.75, 0.95] AS ps,
       arrayMap(x -> round(x, 2), quantilesExact(0.05, 0.25, 0.5, 0.75, 0.95)(speed)) AS qs,
       'exact' AS estimator
FROM (
  SELECT multiIf(
           lat >= 60, '10 m wind (m/s) · Arctic (60°N–90°N)',
           lat >= 30, '10 m wind (m/s) · North mid-lat (30°N–60°N)',
           lat >= -30, '10 m wind (m/s) · Tropics (30°S–30°N)',
           lat >= -60, '10 m wind (m/s) · South mid-lat (60°S–30°S)',
           '10 m wind (m/s) · Antarctic (90°S–60°S)'
         ) AS series,
         multiIf(lat >= 60, 1, lat >= 30, 2, lat >= -30, 3, lat >= -60, 4, 5) AS ord,
         hypot(toFloat64(u), toFloat64(v)) AS speed
  FROM gfs_wind
)
GROUP BY ord, series
ORDER BY ord
```

^latitude-bands

```sql
SELECT min(t) AS begins,
       max(t) + INTERVAL 3 HOUR AS ends,
       label
FROM (
  SELECT label, t,
         dateDiff('hour', toDateTime64('2026-10-07 00:00:00', 3, 'UTC'), t) - 3 * row_number() OVER (PARTITION BY label ORDER BY t) AS grp
  FROM (
    SELECT t, concat(basin, ' ≥ 32.7 m/s') AS label
    FROM basin_steps
    WHERE peak_ms >= 32.7
    UNION ALL
    SELECT t, concat(basin, ' ≥ 24.5 m/s') AS label
    FROM basin_steps
    WHERE peak_ms >= 24.5 AND basin IN ('Gulf & Caribbean', 'North Atlantic', 'Eastern Pacific')
  )
)
GROUP BY label, grp
ORDER BY begins, label
```

^storm-windows

```sql
SELECT g.steps AS steps,
       g.rows AS rows,
       g.peak_ms AS peak_ms,
       b.gulf_peak_ms AS gulf_peak_ms,
       s.gulf_start_ms AS gulf_start_ms,
       s.npac_start_ms AS npac_start_ms,
       b.natl_peak_ms AS natl_peak_ms,
       b.so_median_ms AS so_median_ms,
       b.so_peak_ms AS so_peak_ms,
       b.so_gale_share AS so_gale_share,
       b.gulf_median_ms AS gulf_median_ms,
       b.wpac_median_ms AS wpac_median_ms,
       l.south_mid_p50 AS south_mid_p50,
       l.north_mid_p50 AS north_mid_p50,
       l.tropics_p95 AS tropics_p95
FROM (
  SELECT uniqExact(t) AS steps,
         count() AS rows,
         round(max(hypot(toFloat64(u), toFloat64(v))), 2) AS peak_ms
  FROM gfs_wind
) AS g
CROSS JOIN (
  SELECT maxIf(peak_ms, basin = 'Gulf & Caribbean') AS gulf_peak_ms,
         maxIf(peak_ms, basin = 'North Atlantic') AS natl_peak_ms,
         maxIf(median_ms, basin = 'Southern Ocean') AS so_median_ms,
         maxIf(peak_ms, basin = 'Southern Ocean') AS so_peak_ms,
         round(sumIf(gale_cells, basin = 'Southern Ocean') / sum(gale_cells), 4) AS so_gale_share,
         maxIf(median_ms, basin = 'Gulf & Caribbean') AS gulf_median_ms,
         maxIf(median_ms, basin = 'Western Pacific') AS wpac_median_ms
  FROM basins
) AS b
CROSS JOIN (
  SELECT argMinIf(peak_ms, t, basin = 'Gulf & Caribbean') AS gulf_start_ms,
         argMinIf(peak_ms, t, basin = 'North Pacific') AS npac_start_ms
  FROM basin_steps
) AS s
CROSS JOIN (
  SELECT maxIf(qs[3], series = '10 m wind (m/s) · South mid-lat (60°S–30°S)') AS south_mid_p50,
         maxIf(qs[3], series = '10 m wind (m/s) · North mid-lat (30°N–60°N)') AS north_mid_p50,
         maxIf(qs[5], series = '10 m wind (m/s) · Tropics (30°S–30°N)') AS tropics_p95
  FROM latitude_bands
) AS l
```

^totals
