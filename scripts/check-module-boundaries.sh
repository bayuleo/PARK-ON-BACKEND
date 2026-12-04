#!/usr/bin/env bash
# Memastikan modul tidak mengimpor bagian internal modul lain.
# Boleh:  internal/parking -> internal/wallet           (API publik modul)
# Dilarang: internal/parking -> internal/wallet/store   (query/tabel milik wallet)
set -euo pipefail

cd "$(dirname "$0")/.."
module="$(go list -m)"
status=0

for dir in internal/*/; do
  mod="$(basename "$dir")"
  [ "$mod" = "platform" ] && continue
  # Semua import di modul ini yang menunjuk ke store/ modul lain
  while IFS= read -r line; do
    [ -z "$line" ] && continue
    file="${line%%:*}"
    target="$(echo "$line" | sed -E "s#.*\"${module}/internal/([a-z_]+)/store.*#\1#")"
    if [ "$target" != "$mod" ]; then
      echo "PELANGGARAN: $file mengimpor store milik modul '$target'"
      status=1
    fi
  done < <(grep -rn --include='*.go' "\"${module}/internal/[a-z_]*/store" "$dir" || true)
done

if [ "$status" -eq 0 ]; then
  echo "batas modul OK"
fi
exit "$status"
