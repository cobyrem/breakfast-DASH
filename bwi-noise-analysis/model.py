"""
BWI Runway 28 departure noise model.

Geometry: local East/North metres (equirectangular projection centred near BWI;
error < 0.1 % over the 40 km study area, which is far below the model's other
uncertainties).

Pieces
  * climb profiles       altitude above field vs. distance flown from brake release
  * track builder        RNAV-style path: runway heading -> waypoints -> WONCE, with
                         fly-by turns of a minimum radius
  * noise model          single-event Lmax (dBA) from slant distance, using an
                         NPD-style curve for a CFM56-class narrowbody at departure
                         thrust, plus SAE-AIR-5662-style lateral attenuation for low
                         elevation angles
  * scoring              residential buildings above Lmax thresholds; the optimiser
                         objective is "dB-homes" = sum over homes of
                         max(0, Lmax - threshold)
"""
import math
import numpy as np

LAT0, LON0 = 39.1747, -76.6896          # west (departure) end of runway 28
M_PER_DEG_LAT = 111_132.0
M_PER_DEG_LON = 111_320.0 * math.cos(math.radians(LAT0))
FT = 0.3048
NM = 1852.0
FIELD_ELEV_FT = 146.0


def to_xy(lat, lon):
    lat = np.asarray(lat, float)
    lon = np.asarray(lon, float)
    return (lon - LON0) * M_PER_DEG_LON, (lat - LAT0) * M_PER_DEG_LAT


def to_latlon(x, y):
    x = np.asarray(x, float)
    y = np.asarray(y, float)
    return LAT0 + y / M_PER_DEG_LAT, LON0 + x / M_PER_DEG_LON


# Runway 28 ends (OSM way geometry, including the displaced/extension pieces)
RWY28_START = to_xy(39.17264, -76.65267)   # east end, start of takeoff roll
RWY28_DER = to_xy(39.17474, -76.68962)     # departure end of runway (west end)

# Published fixes (FAA 8260-2 / GlobalAir)
JLENN = to_xy(39 + 10 / 60 + 41.24 / 3600, -(76 + 45 / 60 + 18.19 / 3600))
WONCE = to_xy(39 + 13 / 60 + 11.58 / 3600, -(76 + 58 / 60 + 10.49 / 3600))

MAG_VAR = -11.0   # degrees (west); true = magnetic + MAG_VAR


def mag_to_true(h):
    return (h + MAG_VAR) % 360


# ---------------------------------------------------------------------------
# Climb profiles: (NM from brake release, ft above field)
# Shaped like AEDT/ANP standard departure profiles. "typical" is a 737-800 /
# A320 at medium stage length, which is most BWI departures (Southwest is the
# dominant carrier).
# ---------------------------------------------------------------------------
PROFILES = {
    "light":   dict(weight=0.25, dB=-3.0, pts=[(0, 0), (0.80, 0), (1.8, 1000), (2.6, 1500), (3.9, 3000), (5.2, 4000), (7.5, 6000), (9.8, 8000), (12.5, 10000), (30, 18000)]),
    "typical": dict(weight=0.65, dB=0.0,  pts=[(0, 0), (1.05, 0), (2.3, 1000), (2.9, 1500), (5.4, 3000), (7.0, 4000), (10.5, 6000), (14.0, 8000), (18.0, 10000), (40, 20000)]),
    "heavy":   dict(weight=0.10, dB=+5.0, pts=[(0, 0), (1.40, 0), (3.0, 1000), (3.8, 1500), (7.5, 3000), (9.8, 4000), (14.0, 6000), (19.0, 8000), (24.0, 10000), (50, 20000)]),
}


def altitude_afe_m(dist_m, profile):
    p = np.array(PROFILES[profile]["pts"], float)
    return np.interp(dist_m / NM, p[:, 0], p[:, 1]) * FT


def ground_elev_ft(x, y):
    """Very coarse terrain: ground rises from ~150 ft at BWI to ~500 ft west of
    Columbia (~15 ft/km westward). The Patapsco valley at Elkridge is lower than
    this trend, so the model slightly *under*-states height over Elkridge (i.e.
    it is conservative / noisier there)."""
    return FIELD_ELEV_FT + np.clip(-np.asarray(x) / 1000.0, 0, None) * 14.0


# ---------------------------------------------------------------------------
# Track builder
# ---------------------------------------------------------------------------

def _unit(v):
    n = np.linalg.norm(v)
    return v / n if n > 0 else v


def build_track(waypoints, radius_m=2200.0, step_m=150.0, extend_m=25_000.0):
    """waypoints: list of (x, y) starting at the brake-release point. A fly-by
    turn of radius `radius_m` is inserted at each interior vertex (radius shrinks
    if legs are too short, which the caller penalises). After the last waypoint
    the track continues straight for `extend_m`.

    Returns (pts Nx2, cumulative distance from brake release, feasible flag)."""
    W = [np.asarray(w, float) for w in waypoints]
    last_dir = _unit(W[-1] - W[-2])
    W.append(W[-1] + last_dir * extend_m)

    feasible = True
    pieces = [W[0][None, :]]
    cur = W[0]
    for i in range(1, len(W) - 1):
        a, b, c = W[i - 1], W[i], W[i + 1]
        d1, d2 = _unit(b - a), _unit(c - b)
        cosang = float(np.clip(np.dot(d1, d2), -1, 1))
        theta = math.acos(cosang)          # heading change
        if theta < 1e-3:
            continue
        t = radius_m * math.tan(theta / 2)
        avail = min(np.linalg.norm(b - cur), np.linalg.norm(c - b) / 2)
        r = radius_m
        if t > avail:
            feasible = False
            t = avail * 0.98
            r = t / math.tan(theta / 2)
        p_in = b - d1 * t
        p_out = b + d2 * t
        cross = d1[0] * d2[1] - d1[1] * d2[0]
        normal = np.array([-d1[1], d1[0]]) * (1 if cross > 0 else -1)
        centre = p_in + normal * r
        a0 = math.atan2(p_in[1] - centre[1], p_in[0] - centre[0])
        a1 = math.atan2(p_out[1] - centre[1], p_out[0] - centre[0])
        da = (a1 - a0 + math.pi) % (2 * math.pi) - math.pi
        n = max(2, int(abs(da) * r / step_m) + 1)
        angs = a0 + np.linspace(0, da, n)
        arc = np.c_[centre[0] + r * np.cos(angs), centre[1] + r * np.sin(angs)]
        pieces.append(_densify(cur, p_in, step_m))
        pieces.append(arc)
        cur = p_out
    pieces.append(_densify(cur, W[-1], step_m))
    pts = np.vstack(pieces)
    seg = np.r_[0, np.cumsum(np.linalg.norm(np.diff(pts, axis=0), axis=1))]
    return pts, seg, feasible


def _densify(a, b, step):
    L = np.linalg.norm(b - a)
    n = max(2, int(L / step) + 1)
    t = np.linspace(0, 1, n)[1:]
    return a[None, :] + (b - a)[None, :] * t[:, None]


def length_to(pts, seg, target, tol=400.0):
    """Distance along track to the point nearest `target` (e.g. WONCE)."""
    d = np.linalg.norm(pts - np.asarray(target)[None, :], axis=1)
    return seg[int(np.argmin(d))]


# ---------------------------------------------------------------------------
# Noise
# ---------------------------------------------------------------------------
# Lmax (dBA) vs slant distance for a CFM56-7B-class aircraft at departure
# thrust, shaped like the ANP/AEDT NPD tables (standard distances 200..25000 ft).
NPD_DIST_FT = np.array([200, 400, 630, 1000, 2000, 4000, 6300, 10000, 16000, 25000], float)
NPD_LMAX = np.array([98.5, 92.7, 88.9, 84.8, 78.0, 70.5, 65.2, 59.5, 52.6, 45.3])
CUTBACK_DB = -2.5     # thrust reduction after ~1,000-1,500 ft AFE


def npd_lmax(slant_m):
    lf = np.log10(np.clip(slant_m / FT, 200, 40000))
    return np.interp(lf, np.log10(NPD_DIST_FT), NPD_LMAX, right=None)


def lateral_attenuation(elev_deg, lateral_m):
    """SAE-AIR-5662-style extra attenuation (dB) for sound arriving at shallow
    elevation angles (ground effect + refraction). 0 dB overhead."""
    b = np.clip(elev_deg, 0, 90)
    lam = np.where(b <= 50, 1.137 - 0.0229 * b + 9.72 * np.exp(-0.142 * b), 0.0)
    l = np.clip(lateral_m, 0, None)
    g = np.where(l <= 914, 11.83 * (1 - np.exp(-0.00274 * l)), 10.86)
    return lam * g / 10.86


def lmax_field(track_pts, track_dist, obs_xy, profile, chunk=4000):
    """Max over the track of the single-event level at each observer point."""
    alt_afe = altitude_afe_m(track_dist, profile)
    ac_msl = alt_afe + FIELD_ELEV_FT * FT
    thrust = np.where(alt_afe > 1200 * FT, CUTBACK_DB, 0.0) + PROFILES[profile]["dB"]
    # on the runway (alt 0) the aircraft is still on the ground: shielding by
    # terrain/buildings is large -> ignore ground-roll noise for homes > 1 km away
    airborne = alt_afe > 0
    tp = track_pts[airborne]
    am = ac_msl[airborne]
    th = thrust[airborne]
    out = np.full(len(obs_xy), 0.0)
    gnd = ground_elev_ft(obs_xy[:, 0], obs_xy[:, 1]) * FT
    for s in range(0, len(obs_xy), chunk):
        o = obs_xy[s:s + chunk]
        dx = o[:, None, 0] - tp[None, :, 0]
        dy = o[:, None, 1] - tp[None, :, 1]
        horiz = np.hypot(dx, dy)
        h = np.clip(am[None, :] - gnd[s:s + chunk, None] - 1.5, 30, None)
        slant = np.hypot(horiz, h)
        elev = np.degrees(np.arctan2(h, horiz))
        L = npd_lmax(slant) + th[None, :] - lateral_attenuation(elev, horiz)
        out[s:s + chunk] = L.max(axis=1)
    return out


def height_for_level(level_dba, thrust_db=0.0):
    """Altitude AGL (ft) directly overhead at which Lmax falls to `level_dba`."""
    lv = NPD_LMAX + thrust_db
    return float(10 ** np.interp(-level_dba, -lv, np.log10(NPD_DIST_FT)))
