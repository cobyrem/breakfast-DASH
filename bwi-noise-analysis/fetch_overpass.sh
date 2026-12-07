#!/bin/bash
# usage: ovp.sh outfile query  -- retries the kumi Overpass mirror (some of its backends are down)
out=$1; q=$2
for i in $(seq 1 60); do
  curl -s -m 200 -o "$out.tmp" --data-urlencode "data=$q" https://overpass.kumi.systems/api/interpreter 2>/dev/null
  if [ -s "$out.tmp" ] && ! grep -q -m1 -e "OSM3S Response" -e "<html" "$out.tmp"; then mv "$out.tmp" "$out"; echo "ok $out try $i $(wc -c <"$out")"; exit 0; fi
  sleep 2
done; echo "FAIL $out"; exit 1
