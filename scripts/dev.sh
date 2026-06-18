#!/usr/bin/env bash
# Rift: GUI сам поднимает демон riftd. Для системного TUN появится запрос пароля (pkexec).
set -e
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
exec "$ROOT/bin/rift-gui"
