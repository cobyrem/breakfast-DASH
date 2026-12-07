#!/bin/bash
B0=$(cd $(dirname $0) && pwd); mkdir -p ${1:-data}; cd ${1:-data}; B=$B0/fetch_overpass.sh
lats=(39.08 39.135 39.19 39.245 39.30); lons=(-77.02 -76.93 -76.84 -76.75 -76.66)
for i in 0 1 2 3; do for j in 0 1 2 3; do f=bld_${i}_${j}.csv; [ -s $f ] && continue
 $B $f "[out:csv(::type,::id,::lat,::lon,building,\"building:levels\";true;\"|\")][timeout:150];way[\"building\"](${lats[$i]},${lons[$j]},${lats[$((i+1))]},${lons[$((j+1))]});out center;" &
 while [ $(jobs -r | wc -l) -ge 3 ]; do sleep 1; done
done; done
[ -s landuse.json ] || $B landuse.json '[out:json][timeout:150];(way["landuse"~"^(residential|commercial|industrial|retail|military)$"](39.08,-77.02,39.30,-76.66);relation["landuse"~"^(residential|commercial|industrial|retail|military)$"](39.08,-77.02,39.30,-76.66););out geom;' &
wait; echo ALLDONE
