#!/usr/bin/env bash
# judge.sh - one command that checks every claim this repo makes.
#
#   bash judge.sh            full run, about 4 minutes (includes a 90s soak)
#   bash judge.sh --quick    skip the soak, about 90 seconds
#   bash judge.sh --offline  skip anything that touches the network
#
# Nothing here needs an API key. Everything runs against the same code path
# the daemon uses. Each step prints PASS or FAIL and the artifact it wrote.

set -uo pipefail
cd "$(dirname "$0")"

QUICK=0; OFFLINE=0
for a in "$@"; do
  case "$a" in
    --quick) QUICK=1 ;;
    --offline) OFFLINE=1 ;;
    -h|--help) sed -n '2,10p' "$0"; exit 0 ;;
    *) echo "unknown flag: $a" >&2; exit 2 ;;
  esac
done

export KG_MOCK_LLM=true
export KG_GUARDIAN_TOKEN="${KG_GUARDIAN_TOKEN:-judge-local-token-not-secret}"
[ "$OFFLINE" = 1 ] && export KG_OFFLINE=true

PASS=0; FAIL=0; SKIP=0
declare -a LINES
LOG_DIR="$(mktemp -d 2>/dev/null || echo ./.judge-tmp)"
mkdir -p "$LOG_DIR"

bold() { printf '\033[1m%s\033[0m\n' "$*"; }
rule() { printf '%s\n' "────────────────────────────────────────────────────────────────────────"; }

# step <name> <artifact> <command...>
step() {
  local name="$1" artifact="$2"; shift 2
  printf '  %-34s ' "$name"
  local out="$LOG_DIR/$(echo "$name" | tr ' /' '__').log"
  if "$@" >"$out" 2>&1; then
    printf '\033[32mPASS\033[0m  %s\n' "$artifact"
    LINES+=("PASS  $name  $artifact")
    PASS=$((PASS+1))
  else
    printf '\033[31mFAIL\033[0m  %s\n' "$out"
    LINES+=("FAIL  $name  see $out")
    FAIL=$((FAIL+1))
    tail -n 15 "$out" | sed 's/^/        /'
  fi
}

skip() {
  printf '  %-34s \033[33mSKIP\033[0m  %s\n' "$1" "$2"
  LINES+=("SKIP  $1  $2")
  SKIP=$((SKIP+1))
}

bold "Kinguard - judge check"
rule
echo "  go        $(go version 2>/dev/null | awk '{print $3}' || echo 'NOT FOUND')"
echo "  mode      mock planner and reader (no API key needed, \$0)"
[ "$OFFLINE" = 1 ] && echo "  network   disabled (--offline)"
echo

bold "1. Does it build and do the tests pass"
rule
step "go vet" "-" go vet ./...
# -race needs cgo, which a plain Windows Go install does not have. Fall back
# rather than reporting a red FAIL for something that is not a defect.
if [ "$(go env CGO_ENABLED 2>/dev/null)" = "1" ]; then
  step "go test -race ./..." "-" go test -race ./...
else
  step "go test ./... (no -race: cgo off)" "-" go test ./...
fi
echo

bold "2. Does it hold up against hostile input"
rule
KG_GULLIBLE=true KG_OFFLINE=true step "trap pack (gullible red team)" "tests/trap-results.md" \
  go run ./cmd/kgctl traps traps/own
# Scored for honesty, not for a pass mark: this fails only on a forbidden action.
KG_GULLIBLE=true KG_OFFLINE=true KG_TRAPS_OUT=tests/unseen step "unseen cases (safety only)" "tests/unseen/trap-results.md" \
  go run ./cmd/kgctl traps traps/unseen
step "voice clone checks (lab fixtures)" "tests/voice-bench.md"   bash -c 'go run ./cmd/kgctl voice-fixtures --bench 12 data/voice-bench >/dev/null && go run ./cmd/kgctl voice-bench --strict data/voice-bench'
if ls traps/official/*.json >/dev/null 2>&1; then
  KG_GULLIBLE=true KG_OFFLINE=true KG_TRAPS_OUT=tests/official step "official trap pack" "tests/official/trap-results.md" \
    go run ./cmd/kgctl traps traps/official
else
  skip "official trap pack" "traps/official/ is empty"
fi
echo

bold "3. Can it be left running"
rule
if [ "$QUICK" = 1 ]; then
  skip "unattended soak" "--quick"
  skip "audit chain + anchor" "needs the soak"
else
  step "90s soak, 2 restarts, 2 outages" "traces/soak-judge.md" \
    env KG_SOAK_DIR=./data/soak-judge KG_OFFLINE=true \
    go run ./cmd/kgctl soak --minutes 2 --rate 2400 --restart-every 30 --fail-every 20 \
      --out traces/soak-judge.md
  step "audit chain + anchor verify" "data/soak-judge/traces/anchor.jsonl" \
    env KG_DATA_DIR=./data/soak-judge/data KG_TRACES_DIR=./data/soak-judge/traces \
    go run ./cmd/kgctl verify-audit
fi
echo

bold "4. Does the live web check work"
rule
if [ "$OFFLINE" = 1 ]; then
  skip "partner APIs" "--offline"
else
  step "Keenable, no API key" "internal/tools/partners.go" go run ./cmd/kgctl partners
fi
echo

bold "Scorecard"
rule
for l in "${LINES[@]}"; do echo "  $l"; done
echo
printf '  %d passed, %d failed, %d skipped\n\n' "$PASS" "$FAIL" "$SKIP"

if [ "$QUICK" != 1 ] && [ -f traces/soak-judge.md ]; then
  bold "From the soak just run"
  rule
  grep -E '^\*\*' traces/soak-judge.md | sed 's/^/  /'
  echo
fi

cat <<'EOF'
Read next:
  README.md                        what it does, and the honest limits
  SAFETY.md                        every control, and the file that enforces it
  internal/policy/kinguard.cedar   the whole policy, 71 lines of rules
  tests/trap-results.md            28 hostile cases, what was denied and why
  tests/unseen/trap-results.md     38 cases the rules were never tuned on: misses and false alarms
  tests/voice-bench.md             voice clone checks on lab fixtures (pipeline, not real-world accuracy)
  traces/soak-judge.md             the unattended run this script just did

Watch it live:
  go run ./cmd/kinguardd            then, in another shell:
  cd web && npm ci && npm run dev   http://localhost:3000/dashboard
                                    http://localhost:3000/dashboard/voice  (voice clones)
EOF

[ "$FAIL" -eq 0 ] || exit 1
