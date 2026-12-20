# Waits for the demo's SHELLTEST run (SPIKE_ENV=SHELLTEST=1) to finish,
# sourced by verify/shell-xvfb.sh; prints the SHELLTEST lines.
for _ in $(seq 400); do
	grep -q 'SHELLTEST done' "$out/$name-run.log" 2>/dev/null && break
	kill -0 "$demo" 2>/dev/null || break
	sleep 1
done
grep '^SHELLTEST' "$out/$name-run.log" || { echo "no SHELLTEST lines; log:"; tail -30 "$out/$name-run.log"; }
for _ in $(seq 20); do kill -0 "$demo" 2>/dev/null || break; sleep 0.5; done
demo_exited=1
