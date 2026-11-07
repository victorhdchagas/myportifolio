#!/bin/sh
# Sobe o servidor de sinalização (restart rápido se ele cair) e deixa o nginx
# como PID 1 — assim os sinais do Docker (stop/restart) funcionam normal.
(
  while true; do
    /usr/local/bin/signaling || true
    sleep 1
  done
) &

exec nginx -g 'daemon off;'
