"""
Analyse BWI Runway 28 departures vs. OpenStreetMap homes and search for
RNAV tracks that put fewer homes under loud, low-altitude overflights.

usage: python analyze.py DATA_DIR OUT_DIR
  DATA_DIR holds bld_*.csv (Overpass csv: type|id|lat|lon|building|levels)
           and landuse.json (Overpass json, out geom)
"""
import csv, glob, json, math, os, sys, time
import numpy as np
from scipy.optimize import differential_evolution, minimize
from scipy.spatial import cKDTree
from shapely import STRtree, points
from shapely.geometry import Polygon, MultiPolygon
from shapely.ops import unary_union

import model as m

DATA, OUT = sys.argv[1], sys.argv[2]
os.makedirs(OUT, exist_ok=True)
THRESH = 60.0           # dBA Lmax: below this an overflight is treated as not intrusive
CELL = 150.0            # metres, aggregation grid for homes

# --------------------------------------------------------------------------
# 1. Homes from OSM
# --------------------------------------------------------------------------
RES_WEIGHT = {          # households represented by one OSM building footprint
    "house": 1, "detached": 1, "semidetached_house": 1, "bungalow": 1,
    "residential": 1, "terrace": 1, "farm": 1, "static_caravan": 1,
    "apartments": 10, "dormitory": 10,
}
NON_HOME = {"garage", "garages", "shed", "outbuilding", "carport", "roof", "barn",
            "greenhouse", "hut", "shelter", "storage_tank", "construction", "service",
            "transformer_tower", "kiosk", "toilets", "parking", "boathouse"}

rows = {}
for f in sorted(glob.glob(os.path.join(DATA, "bld_*.csv"))):
    with open(f, newline="") as fh:
        r = csv.reader(fh, delimiter="|")
        next(r, None)
        for t in r:
            if len(t) < 5 or not t[2]:
                continue
            rows[(t[0], t[1])] = (float(t[2]), float(t[3]), t[4])
lat = np.array([v[0] for v in rows.values()])
lon = np.array([v[1] for v in rows.values()])
btype = np.array([v[2] for v in rows.values()])
print(f"buildings: {len(btype):,}")

# landuse polygons
lu = json.load(open(os.path.join(DATA, "landuse.json")))
polys = {"residential": [], "other": []}
for e in lu["elements"]:
    kind = "residential" if e["tags"].get("landuse") == "residential" else "other"
    try:
        if e["type"] == "way":
            g = e.get("geometry") or []
            if len(g) >= 4:
                x, y = m.to_xy([p["lat"] for p in g], [p["lon"] for p in g])
                polys[kind].append(Polygon(np.c_[x, y]).buffer(0))
        else:
            outers = [mm for mm in e.get("members", []) if mm.get("role") == "outer" and mm.get("geometry")]
            for mm in outers:
                g = mm["geometry"]
                if len(g) >= 4 and g[0] == g[-1]:
                    x, y = m.to_xy([p["lat"] for p in g], [p["lon"] for p in g])
                    polys[kind].append(Polygon(np.c_[x, y]).buffer(0))
    except Exception:
        pass
print({k: len(v) for k, v in polys.items()})

bx, by = m.to_xy(lat, lon)
pts_geom = points(np.c_[bx, by])


def inside(kind):
    tree = STRtree(polys[kind])
    idx = tree.query(pts_geom, predicate="within")
    hit = np.zeros(len(bx), bool)
    hit[np.unique(idx[0])] = True
    return hit


in_res = inside("residential")
in_other = inside("other")

w = np.zeros(len(btype))
for k, v in RES_WEIGHT.items():
    w[btype == k] = v
# Untyped buildings ("yes") count as homes when inside residential land use, or
# when outside any mapped non-residential land use (much of Howard County's
# housing is mapped as building=yes without a landuse polygon). Large
# commercial/industrial footprints are mostly inside commercial/industrial
# landuse and therefore excluded.
yes = btype == "yes"
w[yes & in_res] = 1
w[yes & ~in_res & ~in_other] = 0.7      # uncertain: probably a home
w[np.isin(btype, list(NON_HOME))] = 0
print(f"home-equivalents: {w.sum():,.0f}  (typed homes {np.isin(btype, list(RES_WEIGHT)).sum():,}, "
      f"yes-in-residential {(yes & in_res).sum():,}, yes-unclassified {(yes & ~in_res & ~in_other).sum():,})")

# aggregate to cells
keep = w > 0
ci = np.floor(bx[keep] / CELL).astype(int)
cj = np.floor(by[keep] / CELL).astype(int)
key = ci.astype(np.int64) * 100000 + cj
uk, inv = np.unique(key, return_inverse=True)
cw = np.bincount(inv, weights=w[keep])
cx = np.bincount(inv, weights=bx[keep] * w[keep]) / cw
cy = np.bincount(inv, weights=by[keep] * w[keep]) / cw
cells = np.c_[cx, cy].astype(np.float64)
print(f"cells with homes: {len(cells):,}")
tree = cKDTree(cells)

# --------------------------------------------------------------------------
# 2. Scoring a track
# --------------------------------------------------------------------------
MAX_NM = 26.0            # beyond this every profile is above ~10,000 ft
REACH_M = 7000.0         # homes further than this laterally cannot reach THRESH


def evaluate(waypoints, detail=False, step=250.0):
    pts, seg, feas = m.build_track(waypoints, step_m=step)
    sel = seg <= MAX_NM * m.NM
    pts, seg = pts[sel], seg[sel]
    near = sorted(set().union(*tree.query_ball_point(pts[::4], REACH_M)))
    near = np.array(near, int)
    obs = cells[near]
    res = {}
    score = 0.0
    Lmix = np.zeros(len(near))
    for p, cfg in m.PROFILES.items():
        L = m.lmax_field(pts, seg, obs, p)
        res[p] = L
        score += cfg["weight"] * np.sum(cw[near] * np.clip(L - THRESH, 0, None))
        Lmix += cfg["weight"] * 10 ** (L / 10)
    Lmix = 10 * np.log10(np.maximum(Lmix, 1e-9))      # energy-average Lmax over fleet mix
    out = dict(score=score, feasible=feas,
               len_to_wonce_nm=m.length_to(pts, seg, m.WONCE) / m.NM)
    if detail:
        out.update(pts=pts, seg=seg, near=near, L=res, Lmix=Lmix)
        for t in (60, 65, 70, 75):
            out[f"homes_ge{t}"] = float(np.sum(cw[near][Lmix >= t]))
            out[f"homes_typ_ge{t}"] = float(np.sum(cw[near][res['typical'] >= t]))
    return out


S, D = np.array(m.RWY28_START), np.array(m.RWY28_DER)
rwy_dir = (D - S) / np.linalg.norm(D - S)


def P(dist_nm):
    return D + rwy_dir * dist_nm * m.NM


# Elkridge (Patapsco side) reference point for the "early right turn" illustration
ELK = np.array(m.to_xy(39.2126, -76.7136))

BASELINES = {
    "Current (2024 amendment): hdg 285 -> JLENN -> WONCE":
        [S, D, m.JLENN, m.WONCE],
    "Illustrative early right turn toward Elkridge (2015-style)":
        [S, D, P(0.6), ELK + np.array([-3500, 1200]), m.WONCE],
    "Runway heading to 8 NM, then direct WONCE":
        [S, D, P(8.0), m.WONCE],
}

results = {}
for name, wps in BASELINES.items():
    r = evaluate(wps, detail=True)
    results[name] = dict(wps=wps, **r)
    print(f"{name:62s} score {r['score']:10.0f}  >=65 {r['homes_ge65']:7.0f}  >=70 {r['homes_ge70']:6.0f}  len {r['len_to_wonce_nm']:.2f} NM")

base_len = results["Current (2024 amendment): hdg 285 -> JLENN -> WONCE"]["len_to_wonce_nm"]

# --------------------------------------------------------------------------
# 3. Optimiser: runway heading for d0, then two free RNAV waypoints, then WONCE
#    params = d0_nm, wp1_x, wp1_y, wp2_x, wp2_y (km)
# --------------------------------------------------------------------------

def wps_from(params):
    d0, x1, y1, x2, y2 = params
    return [S, D, P(d0), np.array([x1, y1]) * 1000, np.array([x2, y2]) * 1000, m.WONCE]


def objective(params, max_extra):
    r = evaluate(wps_from(params), step=300.0)
    pen = 0.0
    if not r["feasible"]:
        pen += 5e5
    extra = r["len_to_wonce_nm"] - base_len
    if extra > max_extra:
        pen += 2e5 * (extra - max_extra)
    return r["score"] + pen


BOUNDS = [(0.3, 4.0), (-14, -3), (-9, 9), (-22, -8), (-9, 10)]
options = {}
for max_extra in (1.0, 3.0, 6.0):
    t0 = time.time()
    de = differential_evolution(objective, BOUNDS, args=(max_extra,), seed=1, popsize=10,
                                maxiter=35, tol=1e-4, polish=False, workers=1)
    loc = minimize(objective, de.x, args=(max_extra,), method="Nelder-Mead",
                   bounds=BOUNDS, options=dict(maxiter=250, xatol=0.02, fatol=1))
    best = loc.x if loc.fun < de.fun else de.x
    name = f"Optimised, at most +{max_extra:g} NM extra"
    r = evaluate(wps_from(best), detail=True)
    results[name] = dict(wps=wps_from(best), params=best.tolist(), **r)
    print(f"{name:62s} score {r['score']:10.0f}  >=65 {r['homes_ge65']:7.0f}  >=70 {r['homes_ge70']:6.0f}  "
          f"len {r['len_to_wonce_nm']:.2f} NM  params {np.round(best, 2)}  ({time.time()-t0:.0f}s)")

# --------------------------------------------------------------------------
# 4. Export
# --------------------------------------------------------------------------
def track_export(r):
    pts, seg = r["pts"], r["seg"]
    la, lo = m.to_latlon(pts[:, 0], pts[:, 1])
    alt = {p: (m.altitude_afe_m(seg, p) / m.FT).round(0).tolist() for p in m.PROFILES}
    gnd = m.ground_elev_ft(pts[:, 0], pts[:, 1])
    return dict(lat=np.round(la, 5).tolist(), lon=np.round(lo, 5).tolist(),
                dist_nm=np.round(seg / m.NM, 2).tolist(),
                alt_afe_ft=alt,
                agl_typ_ft=(np.array(alt["typical"]) + m.FIELD_ELEV_FT - gnd).round(0).tolist())


export = dict(threshold_dba=THRESH, base_len_nm=base_len,
              overhead_height_ft={str(L): [round(m.height_for_level(L, m.CUTBACK_DB)), round(m.height_for_level(L))]
                                  for L in (55, 60, 65, 70, 75)},
              routes={})
for name, r in results.items():
    la, lo = m.to_latlon(np.array([p[0] for p in r["wps"]]), np.array([p[1] for p in r["wps"]]))
    export["routes"][name] = dict(
        score=round(r["score"]), len_to_wonce_nm=round(r["len_to_wonce_nm"], 2),
        extra_nm=round(r["len_to_wonce_nm"] - base_len, 2),
        homes={str(t): round(r[f"homes_ge{t}"]) for t in (60, 65, 70, 75)},
        homes_typical={str(t): round(r[f"homes_typ_ge{t}"]) for t in (60, 65, 70, 75)},
        waypoints=[[round(a, 5), round(b, 5)] for a, b in zip(la[1:], lo[1:])],
        track=track_export(r))
    # per-cell fleet-mix Lmax for the map (only cells >= 55 dBA)
    keepc = r["Lmix"] >= 55
    cla, clo = m.to_latlon(cells[r["near"][keepc], 0], cells[r["near"][keepc], 1])
    export["routes"][name]["cells"] = [[round(a, 5), round(b, 5), round(float(c), 1), round(float(l), 1)]
                                       for a, b, c, l in zip(cla, clo, cw[r["near"][keepc]], r["Lmix"][keepc])]

# home density for the base map (all cells)
hla, hlo = m.to_latlon(cells[:, 0], cells[:, 1])
export["homes"] = [[round(a, 4), round(b, 4), round(float(c), 1)] for a, b, c in zip(hla, hlo, cw)]
export["runways"] = json.load(open(os.path.join(DATA, "runways.json")))["elements"]
export["fixes"] = {"JLENN": list(m.to_latlon(*m.JLENN)), "WONCE": list(m.to_latlon(*m.WONCE))}
export["stats"] = dict(buildings=int(len(btype)), home_equiv=float(w.sum()))
json.dump(export, open(os.path.join(OUT, "results.json"), "w"), default=float)
print("wrote", os.path.join(OUT, "results.json"))
