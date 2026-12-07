# BWI Runway 28 departure noise routing

A screening analysis of westbound departures from BWI's longest runway (10/28, 10,502 ft).
It counts how many OpenStreetMap homes each candidate RNAV track exposes to loud, low-altitude overflights,
and searches for tracks that expose fewer.

Report page: `site/index.html` (reads `site/results.json`).

## Run

```
pip install numpy scipy shapely
./fetch_osm.sh data          # OSM buildings + land use via Overpass (retries a flaky mirror)
# runway geometry: put Overpass `way["aeroway"="runway"](39.15,-76.70,39.20,-76.64); out tags geom;` JSON in data/runways.json
python analyze.py data site  # baselines + optimiser (~30 min), writes site/results.json
python areas.py site/results.json
```

## Model (see `model.py`)
- Climb profiles shaped like AEDT standard departures (light / typical 737-A320 / heavy; 25/65/10 % mix).
- Lmax from a CFM56-class noise-power-distance curve, cutback after ~1,200 ft, SAE AIR 5662-style lateral attenuation.
- Homes = residential OSM buildings (apartments x10; untyped buildings outside mapped land use x0.7).
- Objective: sum over homes of dB above 60 dBA; 2.2 km fly-by turn radius; fixed exit at WONCE.

Screening model only, not an FAA AEDT study; see the Limits section of the report.
