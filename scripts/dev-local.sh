#!/usr/bin/env sh
# Desenvolvimento local completo: site (astro dev) + servidor Go (CRM de links
# e sinalização) no mesmo processo de trabalho. O Go sobe em 127.0.0.1:8090 e
# o astro dev repassa /api/, /reuniao/admin/api/ e /tapin/admin/api/ para ele
# (ver vite.server.proxy em astro.config.mjs) — mesmo papel do nginx em produção.
#
#   ./scripts/dev-local.sh              # site em http://localhost:4321
#
# Painéis locais: http://localhost:4321/tapin/admin (CRM) e /reuniao/admin.
# No primeiro acesso cada um pede para definir a senha de admin.
# Os dados (keys.json e crm.json) ficam em $PORTFOLIO_DATA_DIR, ou em
# ~/.local/share/victorhugo-portfolio por padrão — nada toca o /data do container.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DATA_DIR="${PORTFOLIO_DATA_DIR:-$HOME/.local/share/victorhugo-portfolio}"
API_ADDR="${PORTFOLIO_API_ADDR:-127.0.0.1:8090}"

mkdir -p "$DATA_DIR"

# Compila antes de subir: assim o PID abaixo é do servidor de verdade e o trap
# o encerra ao sair (go run deixaria o filho órfão).
BIN_DIR="$(mktemp -d)"
trap 'rm -rf "$BIN_DIR"' EXIT
( cd "$ROOT/signaling" && go build -o "$BIN_DIR/portfolio-api" . )

"$BIN_DIR/portfolio-api" -addr "$API_ADDR" -data "$DATA_DIR" &
API_PID=$!
trap 'kill "$API_PID" 2>/dev/null || true; rm -rf "$BIN_DIR"' EXIT INT TERM

echo "Go (CRM + sinalização) em http://$API_ADDR — dados em $DATA_DIR"
cd "$ROOT"
exec pnpm dev
