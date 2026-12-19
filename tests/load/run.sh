#!/bin/sh
# Load, throughput and queue-recovery tests against a disposable Tempora
# stack (its own compose project, ports and volumes; deleted afterwards).
# Results go to tests/load/results/<timestamp>/.
#
#   sh tests/load/run.sh            full run (about 20 minutes)
#   KEEP_STACK=1 sh tests/load/run.sh   leave the stack running afterwards
#
# Requires Docker and Go. k6 runs from the grafana/k6 image.
set -eu

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
out="$here/results/$(date -u +%Y%m%dT%H%M%SZ)"
mkdir -p "$out"

export TEMPORA_E2E_PROJECT=tempora-load
export E2E_HTTP_PORT="${LOAD_HTTP_PORT:-8288}" E2E_HTTPS_PORT=8643 E2E_SMTP_PORT="${LOAD_SMTP_PORT:-2725}" E2E_PREVIEW_PORT=8289
# One machine generates all traffic, so the per-client limits are raised
# far above production values; the rate limiter is tested by the e2e suite.
export E2E_CREATE_PER_HOUR=10000 E2E_CREATE_BURST=1000 E2E_API_PER_MINUTE=100000
# Postfix's per-client connection limits (10 at once, 30 a minute) would
# otherwise cap the whole test at 30 messages a minute.
export E2E_SMTP_LIMIT_EXCEPTIONS="0.0.0.0/0 [::]/0"
export E2E_MAILBOX_LIFETIME="${LOAD_MAILBOX_LIFETIME:-10m}"
stack="$root/tests/e2e/stack.sh"
base="http://localhost:$E2E_HTTP_PORT"
k6base="http://host.docker.internal:$E2E_HTTP_PORT"
smtp="127.0.0.1:$E2E_SMTP_PORT"
smtpload="$out/smtpload"
phases="${PHASES:-A B C D}"   # B and D need the seed written by A
want() { case " $phases " in *" $1 "*) return 0 ;; *) return 1 ;; esac; }

log() { printf '\n== %s  %s\n' "$(date -u +%H:%M:%S)" "$*"; }

sample_stats() { # file
  echo "time,container,cpu_percent,mem_usage" > "$1"
  while :; do
    docker stats --no-stream --format '{{.Name}},{{.CPUPerc}},{{.MemUsage}}' |
      grep '^tempora-load-' | sed "s/^/$(date -u +%H:%M:%S),/" >> "$1"
    sleep 2
  done
}

sample_queue() { # file
  echo "time,queued,processing,retry,delivered" > "$1"
  while :; do
    s="$(sh "$stack" exec mailer tempora-mailer queue stats 2>/dev/null || true)"
    if [ -n "$s" ]; then
      printf '%s,%s,%s,%s,%s\n' "$(date -u +%H:%M:%S)" \
        "$(echo "$s" | awk '$1=="queued"{print $2}')" "$(echo "$s" | awk '$1=="processing"{print $2}')" \
        "$(echo "$s" | awk '$1=="retry"{print $2}')" "$(echo "$s" | awk '$1=="delivered"{print $2}')" >> "$1"
    fi
    sleep 1
  done
}

bg_pids=""
stop_samplers() { for p in $bg_pids; do kill "$p" 2>/dev/null || true; done; bg_pids=""; }
cleanup() {
  stop_samplers
  sh "$stack" logs api mailer postfix > "$out/stack.log" 2>&1 || true
  if [ -z "${KEEP_STACK:-}" ]; then sh "$stack" down >/dev/null 2>&1 || true; fi
}
trap cleanup EXIT

log "building smtpload"
(cd "$root" && go build -o "$smtpload" ./tests/load/smtpload)

log "starting the load stack"
sh "$stack" up > "$out/stack-up.log" 2>&1
docker compose -p tempora-load images --format json 2>/dev/null > "$out/images.json" || true
{ uname -a; docker info --format 'Docker {{.ServerVersion}}, {{.NCPU}} CPUs, {{.MemTotal}} bytes memory'; } > "$out/environment.txt"

a_started=$(date +%s)
if want A; then
log "A: SMTP throughput (1000 messages with 16 KiB attachments, 20 concurrent senders)"
sample_stats "$out/stats-smtp.csv" & bg_pids="$bg_pids $!"
sample_queue "$out/queue-smtp.csv" & bg_pids="$bg_pids $!"
"$smtpload" -http "$base" -smtp "$smtp" -mailboxes 50 -messages 1000 -concurrency 20 \
  -attachment-bytes 16384 -seed "$out/seed.json" > "$out/smtp-throughput.json"
stop_samplers
cat "$out/smtp-throughput.json"

fi
if want B; then
log "B: HTTP load (visitors, address creation, inbox refreshes, message and attachment reads; 2 minutes)"
sample_stats "$out/stats-http.csv" & bg_pids="$bg_pids $!"
docker run --rm -v "$here:/scripts:ro" -v "$out:/out" \
  -e BASE_URL="$k6base" -e SEED=/out/seed.json -e SUMMARY=/out/k6-http.json -e DURATION=2m \
  grafana/k6:1.5.0 run --quiet /scripts/http.js > "$out/k6-http.txt" 2>&1 || echo "k6 thresholds not met (see k6-http.txt)"
stop_samplers
tail -40 "$out/k6-http.txt"

fi
if want C; then
log "C: queue growth and crash recovery (600 messages, 30 senders, mailer killed half way)"
sample_stats "$out/stats-recovery.csv" & bg_pids="$bg_pids $!"
sample_queue "$out/queue-recovery.csv" & bg_pids="$bg_pids $!"
"$smtpload" -http "$base" -smtp "$smtp" -mailboxes 10 -messages 600 -concurrency 30 -attachment-bytes 0 \
  -during "sh '$stack' compose kill -s SIGKILL mailer && sh '$stack' compose start mailer" \
  -timeout 20m > "$out/queue-recovery.json" || echo "queue recovery run reported a failure"
stop_samplers
cat "$out/queue-recovery.json"

fi
if want D; then
log "D: cleanup under load (mailboxes from A and B expire; light traffic continues)"
# Run traffic until phase A's and B's mailboxes have expired and the
# retention worker (1-minute interval) has swept them: lifetime after phase
# A started, plus phase B's 2 minutes, plus 3 minutes of margin.
lifetime_secs=$(echo "$E2E_MAILBOX_LIFETIME" | awk '/m$/{print $0*60} /h$/{print $0*3600} /s$/{print $0+0}')
cleanup_secs=$(( a_started + lifetime_secs + 300 - $(date +%s) ))
[ "$cleanup_secs" -lt 60 ] && cleanup_secs=60
sample_stats "$out/stats-cleanup.csv" & bg_pids="$bg_pids $!"
docker run --rm -v "$here:/scripts:ro" -v "$out:/out" \
  -e BASE_URL="$k6base" -e SEED=/out/seed.json -e SUMMARY=/out/k6-cleanup.json -e DURATION="${cleanup_secs}s" \
  -e SCENARIOS=visitors,create -e VISITOR_RATE=10 -e CREATE_RATE=2 \
  grafana/k6:1.5.0 run --quiet /scripts/http.js > "$out/k6-cleanup.txt" 2>&1 || echo "k6 thresholds not met (see k6-cleanup.txt)"
stop_samplers
sh "$stack" logs api 2>/dev/null | grep '"retention sweep' > "$out/retention-sweeps.log" || true
cat "$out/retention-sweeps.log"

fi
sh "$stack" exec mailer tempora-mailer queue stats > "$out/queue-final.txt" 2>&1 || true
docker system df -v 2>/dev/null | grep 'tempora-load' > "$out/volumes.txt" || true
log "results in $out"
