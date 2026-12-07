"""Add per-community counts (homes >= 65 dBA) to results.json. Boxes are rough."""
import json, sys
AREAS = {  # name: (south, north, west, east)
    "Elkridge": (39.185, 39.245, -76.775, -76.690),
    "Hanover": (39.150, 39.185, -76.760, -76.690),
    "Columbia (east and north)": (39.170, 39.250, -76.860, -76.775),
    "Columbia (west and south)": (39.150, 39.230, -76.930, -76.860),
    "Ellicott City": (39.245, 39.300, -76.900, -76.760),
    "Jessup / Savage / N. Laurel": (39.095, 39.170, -76.860, -76.740),
    "Clarksville / Fulton": (39.130, 39.240, -77.000, -76.930),
}
f = sys.argv[1]
d = json.load(open(f))
for n, r in d["routes"].items():
    out = {}
    for a, (s, nn, w, e) in AREAS.items():
        out[a] = {str(t): round(sum(c[2] for c in r["cells"] if s <= c[0] < nn and w <= c[1] < e and c[3] >= t)) for t in (60, 65, 70)}
    r["by_area"] = out
d["areas"] = AREAS
json.dump(d, open(f, "w"))
for n, r in d["routes"].items():
    print(n[:40].ljust(40), {a[:12]: v["65"] for a, v in r["by_area"].items()})
