#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
GO_BIN="${GO:-$(command -v go || echo "$HOME/.local/bin/go")}"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

"$GO_BIN" build -o "$TMP_DIR/rufuzzy" "$ROOT/cmd/rufuzzy"

cat > "$TMP_DIR/catalog.tsv" <<'EOF'
id	title
1	Xiaomi
2	Grundfos
3	Kärcher
4	ООО «ТехноМир»
5	iPhone 14
6	iPhone 15
EOF

cat > "$TMP_DIR/queries.tsv" <<'EOF'
req_id	query
101	ксяоми
102	грюндфос
103	Техномир ГК
104	iPhone 14
EOF

"$TMP_DIR/rufuzzy" version
"$TMP_DIR/rufuzzy" index --in "$TMP_DIR/catalog.tsv" --out "$TMP_DIR/catalog.rfz" --col 2 --header
"$TMP_DIR/rufuzzy" match --index "$TMP_DIR/catalog.rfz" --in "$TMP_DIR/queries.tsv" --col 2 --header --top 2 --workers 4
