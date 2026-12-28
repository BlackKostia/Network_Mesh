dir=$1; mac=$2
ns="ip netns exec"
for n in lan pc tv; do for d in $($ns nmd-$n ls /sys/class/net); do $ns nmd-$n ethtool -K $d tso off gso off gro off 2>/dev/null; done; done
$ns nmd-lan iperf3 -s -D -p 5201 >/dev/null
cpu(){ awk '/^cpu /{print $2+$3+$4+$6+$7+$8+$9}' /proc/stat; }
run(){ for r in 100M 500M 0; do a=$(cpu); t0=$(date +%s.%N)
 $ns nmd-tv ping -q -i 0.01 -c 350 $2 > /tmp/ping & o=$($ns nmd-tv iperf3 -c $2 -R -t 4 -b $r -J); b=$(cpu); t1=$(date +%s.%N); wait
 echo "RESULT $1 | limit $r | $(echo "$o" | jq '.end.sum_received.bits_per_second/1e6|round') Mbit/s | processor $(echo "($b-$a)/($t1-$t0)" | bc -l | cut -c1-5)% of one core | ping under load $(tail -1 /tmp/ping)"; done
 echo "RESULT $1 | quiet | $($ns nmd-tv ping -q -i 0.01 -c 300 $2 | tail -1)"; }
sleep 1; a=$(cpu); sleep 2; b=$(cpu); echo "RESULT idle $(( (b-a)/2 ))% of one core"; lscpu | grep Model
run "past the computer" 192.168.7.1
run "through the computer" 203.0.113.1
printf '{"names":["%s"],"user":65534}' $mac > $dir/etc/home-names.json
for i in $(seq 30); do grep -q '"names"' $dir/run/state.json && break; sleep .2; done; grep -c '"names"' $dir/run/state.json
run "through, with names" 203.0.113.1
pkill -x iperf3
