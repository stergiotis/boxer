---
type: reference
audience: contributor
status: draft
scene:
  launch: play
  size: 1920x1200
  stepSettleMs: 350
  env:
    BOXER_PLAY_WINDOW_SIZE: "1888x1100"
    BOXER_PLAY_AUTORUN: "1"
    BOXER_PLAY_FOCUS_CHART: "1"
  requires: ["clickhouse"]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chart labels

Chart — a `label` column names the points (ADR-0172, update of 2026-12-10):
a label sits beside its point where there is room, and in a crowd moves to
free space on a leader line. The Line chip then draws the same points as a
line, which the labels stay off.

```sql
WITH chart_opts AS (SELECT 'scatter' AS mark, 'weight, 1000 lb' AS x_title, 'miles per gallon' AS y_title)
SELECT wt AS x, mpg, car AS label
FROM values('car String, mpg Float64, wt Float64',
  ('Mazda RX4', 21.0, 2.620), ('Mazda RX4 Wag', 21.0, 2.875), ('Datsun 710', 22.8, 2.320),
  ('Hornet 4 Drive', 21.4, 3.215), ('Hornet Sportabout', 18.7, 3.440), ('Valiant', 18.1, 3.460),
  ('Duster 360', 14.3, 3.570), ('Merc 240D', 24.4, 3.190), ('Merc 230', 22.8, 3.150),
  ('Merc 280', 19.2, 3.440), ('Merc 280C', 17.8, 3.440), ('Merc 450SE', 16.4, 4.070),
  ('Merc 450SL', 17.3, 3.730), ('Merc 450SLC', 15.2, 3.780), ('Cadillac Fleetwood', 10.4, 5.250),
  ('Lincoln Continental', 10.4, 5.424), ('Chrysler Imperial', 14.7, 5.345), ('Fiat 128', 32.4, 2.200),
  ('Honda Civic', 30.4, 1.615), ('Toyota Corolla', 33.9, 1.835), ('Toyota Corona', 21.5, 2.465),
  ('Dodge Challenger', 15.5, 3.520), ('AMC Javelin', 15.2, 3.435), ('Camaro Z28', 13.3, 3.840),
  ('Pontiac Firebird', 19.2, 3.845), ('Fiat X1-9', 27.3, 1.935), ('Porsche 914-2', 26.0, 2.140),
  ('Lotus Europa', 30.4, 1.513), ('Ford Pantera L', 15.8, 3.170), ('Ferrari Dino', 19.7, 2.770),
  ('Maserati Bora', 15.0, 3.570), ('Volvo 142E', 21.4, 2.780))
ORDER BY wt
```

```jsonl trace
{"do":"wait","name":"Run","comment":"the app has mounted"}
{"do":"wait","name":"Scatter","settleMs":1500,"comment":"the mark chips are drawn once the result has folded"}
{"do":"capture","text":"08_chart_labels_scatter"}
{"do":"click","name":"Line","pointer":true,"settleMs":600}
{"do":"capture","text":"08_chart_labels_line"}
```
