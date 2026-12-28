dir=$1; mac=$2
ns="ip netns exec"
for n in lan pc tv; do for d in $($ns nmd-$n ls /sys/class/net); do $ns nmd-$n ethtool -K $d tso off gso off gro off 2>/dev/null; done; done
$ns nmd-lan python3 $GITHUB_WORKSPACE/.github/pace.py serve &
cpu(){ awk '/^cpu /{print $2+$3+$4+$6+$7+$8+$9}' /proc/stat; }
run(){ for r in 100 500; do echo "RESULT $1 | $($ns nmd-tv python3 $GITHUB_WORKSPACE/.github/pace.py get $2 $r 6)"; done; }
sleep 1; a=$(cpu); sleep 2; b=$(cpu); echo "RESULT idle $(( (b-a)/2 ))% of one core"; lscpu | grep Model
run "past the computer" 192.168.7.1
run "through the computer" 203.0.113.1
printf '{"names":["%s"],"user":65534}' $mac > $dir/etc/home-names.json
for i in $(seq 30); do grep -q '"names"' $dir/run/state.json && break; sleep .2; done; grep -c '"names"' $dir/run/state.json
run "through, with names" 203.0.113.1
kill %1
