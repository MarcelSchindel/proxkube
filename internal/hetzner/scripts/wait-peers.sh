#!/bin/bash
# A new vSwitch can take minutes until it carries traffic.
for peer in @@PEERS_PRIVATE@@; do
  for i in $(seq 60); do
    ping -c1 -W2 -M do -s 1372 "$peer" >/dev/null 2>&1 && { echo "$peer answers"; continue 2; }
    [ $((i % 15)) != 0 ] || echo "still waiting for $peer"
    sleep 3
  done
  echo "$peer does not answer through the vSwitch"; exit 1
done
