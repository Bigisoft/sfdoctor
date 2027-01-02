#!/bin/sh
# Installs the built package next to a harmless add-on on a throwaway machine
# (as root, with systemd and a system bus) and drives the real helper over the
# bus. Usage: rpm/test-package.sh <sfdoctor rpm> <folder with the dummy packages>
# <the quietphone program, which answers that there is no call>
set -u
RPM=$1
D=$2
QUIET=$3
T=/usr/share/sfdoctor-dummy-target/page.conf
MARK='# sfdoctor-dummy'
STORE=/home/.sfdoctor
W=$(mktemp -d)
trap 'rm -rf "$W" /run/sfdoctor-dummy-slow' EXIT
[ ! -e /usr/share/jolla-settings ] || { echo "this looks like a phone: not run"; exit 1; }

fail() { echo "FAILED: $NOW: $*"; cat "$W/last" 2>/dev/null; echo; systemctl status sfdoctor --no-pager 2>&1 | tail -15; exit 1; }
ok() { echo "ok: $NOW"; }

# one call of the helper; its answer goes to $W/last
call() {
    gdbus call --system --timeout 120 --dest org.sfdoctor --object-path /org/sfdoctor --method "org.sfdoctor.$@" > "$W/raw" 2>&1 ||
        { cat "$W/raw"; fail "$1 has no answer"; }
    python3 - "$W/raw" > "$W/last" <<'EOF' || fail "$1 has an odd answer"
import ast, json, sys
print(json.dumps(json.loads(ast.literal_eval(open(sys.argv[1]).read())[0])))
EOF
}
# is WHAT: a Python expression about the last answer; a is the dummy
is() {
    python3 - "$W/last" "$1" <<'EOF' || fail "not true: $1"
import json, sys
r = json.load(open(sys.argv[1]))
a = next((x for x in r.get("addons") or [] if x["id"] == "sfdoctor-dummy"), None)
sys.exit(0 if eval(sys.argv[2]) else 1)
EOF
}
# a change, until it has ended
change() {
    call "$@"
    is 'r["ok"]'
    n=0
    while :; do
        call Status
        python3 -c 'import json,sys; sys.exit(1 if json.load(open(sys.argv[1]))["job"] else 0)' "$W/last" && break
        n=$((n + 1)); [ $n -lt 120 ] || fail "$1 does not end"
        sleep 0.5
    done
}
marked() { grep -qxF "$MARK" $T; }
running() { systemctl is-active --quiet sfdoctor-dummy && systemctl is-enabled --quiet sfdoctor-dummy; }
version() { rpm -q --qf '%{VERSION}' "$1"; }

NOW=fine
# Debian's rpm warns on each call that this is not its own way to install
quiet() { ! grep -v '^rpm: ' "$1"; }
rpm -q --whatprovides /bin/sh >/dev/null 2>&1 || rpm -i "$D"/sfdoctor-dummy-sh-1-1.noarch.rpm
rpm -i "$D"/sfdoctor-dummy-target-1-1.noarch.rpm "$D"/sfdoctor-dummy-1-1.noarch.rpm "$D"/sfdoctor-dummy-extra-1-1.noarch.rpm || fail "the dummy does not install"
# the phone's own packages that it needs are not on this machine
rpm -i --nodeps "$RPM" > "$W/install" 2>&1 || { cat "$W/install"; fail "it does not install"; }
quiet "$W/install" || { fail "the install says something"; }
marked || fail "the dummy is not in place"
! systemctl is-active --quiet sfdoctor || fail "the helper runs although nobody asked"
[ ! -e $STORE ] || fail "the install made the store"
# a description: one for files and the service, one for the line
n=0; until gdbus call --system --dest org.freedesktop.DBus --object-path /org/freedesktop/DBus \
    --method org.freedesktop.DBus.ListActivatableNames | grep -q org.sfdoctor; do
    n=$((n + 1)); [ $n -lt 20 ] || fail "the bus does not know the helper"; sleep 0.5
done
call Check
is 'r["ok"] and r["count"] == 1 and r["problems"] == 0 and r["doctor"] == ""'
is 'a["state"] == "fine" and a["name"] == "Dummy" and a["installed"] == "1" and a["can"]["off"] and a["copy"] == "none"'
[ "$(stat -c '%a %U' $STORE)" = "700 root" ] || fail "the store is open"
[ "$(stat -c %a /var/lib/sfdoctor/state.json)" = 600 ] || fail "the state can be read"
su -s /bin/sh nobody -c 'cat /var/lib/sfdoctor/fingerprint' | grep -q 'sfdoctor-dummy-target=1-1@' || fail "the user cannot read the fingerprint"
rpm -V --nodeps sfdoctor || fail "its own files differ"
ok

NOW='unknown call state'
# nobody on this machine can say whether there is a call
call SwitchOff sfdoctor-dummy
is 'not r["ok"] and r["error"] == "unknown_call"'
running || fail "the service does not run"
cat > /etc/dbus-1/system.d/quietphone.conf <<'EOF'
<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-BUS Bus Configuration 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig><policy user="root"><allow own="com.nokia.mce"/><allow send_destination="com.nokia.mce"/></policy></busconfig>
EOF
systemctl reload dbus
systemd-run --quiet --unit=quietphone "$QUIET" /usr/share/sfdoctor/platform.json || fail "the stand-in does not start"
n=0; until gdbus call --system --dest com.nokia.mce --object-path /com/nokia/mce/request \
    --method com.nokia.mce.request.get_call_state > "$W/last" 2>&1; do
    n=$((n + 1)); [ $n -lt 20 ] || fail "the stand-in has no answer"; sleep 0.5
done
call Status
is 'a["why"] == []'
ok

NOW='copy from incoming'
cp "$D"/sfdoctor-dummy-1-1.noarch.rpm "$D"/sfdoctor-dummy-extra-1-1.noarch.rpm "$D"/sfdoctor-dummy-target-2-1.noarch.rpm $STORE/incoming/
call Check
is 'a["copy"] == "saved" and r["stored"] > 0'
[ -z "$(ls $STORE/incoming)" ] || fail "incoming is not empty"
[ "$(find $STORE/packages -type f | wc -l)" = 2 ] || fail "not two files"
ok

NOW=damage
echo broken > /usr/share/sfdoctor-dummy/a
call Check
is 'a["state"] == "problem" and a["reason"] == "files" and a["files"] == ["a"] and a["can"]["repair"]'
change Repair sfdoctor-dummy
is 'r["result"]["ok"] and a["state"] == "fine"'
[ -z "$(rpm -V --nodeps sfdoctor-dummy)" ] || fail "rpm finds differences"
ok

NOW='trigger undone'
rpm -U --replacepkgs "$D"/sfdoctor-dummy-target-1-1.noarch.rpm || fail "the target does not install"
marked || fail "the trigger did not run"
sleep 1; rpm -U "$D"/sfdoctor-dummy-target-2-1.noarch.rpm || fail "the newer target does not install"
sed -i "/^$MARK\$/d" $T
call Check
is 'r["why"] == "update" and a["reason"] == "update" and a["text"] == "The line is missing."'
change Repair sfdoctor-dummy
is 'r["result"]["ok"] and a["state"] == "step" and a["step"] == "home" and r["steps"] == 1'
marked || fail "the line is not back"
ok

NOW='switch off and on'
change SwitchOff sfdoctor-dummy
is 'r["result"]["ok"] and a["state"] == "off" and a["can"]["on"] and r["problems"] == 0'
[ "$(cat $T)" = "$(printf 'version 2\nanchor\nend')" ] || fail "the file is not the original"
! systemctl is-active --quiet sfdoctor-dummy || fail "the service runs"
! systemctl is-enabled --quiet sfdoctor-dummy || fail "the service starts with the phone"
sleep 1; rpm -U --replacepkgs "$D"/sfdoctor-dummy-target-2-1.noarch.rpm
call Check
is 'a["state"] == "problem" and a["reason"] == "again" and a["can"]["off"]'
change SwitchOn sfdoctor-dummy
is 'r["result"]["ok"] and a["state"] in ("step", "fine")'
marked || fail "the line is not back"
running || fail "the service does not run"
ok

NOW='go back'
call Status
is 'a["previous"] == "" and not a["can"]["back"]'
rpm -U "$D"/sfdoctor-dummy-2-1.noarch.rpm "$D"/sfdoctor-dummy-extra-2-1.noarch.rpm
cp "$D"/sfdoctor-dummy-2-1.noarch.rpm "$D"/sfdoctor-dummy-extra-2-1.noarch.rpm $STORE/incoming/
call Check
is 'a["installed"] == "2" and a["previous"] == "1" and a["can"]["back"] and a["copy"] == "saved"'
change GoBack sfdoctor-dummy
is 'r["result"]["ok"] and a["installed"] == "1" and a["previous"] == "2" and a["copy"] == "saved"'
[ "$(version sfdoctor-dummy) $(version sfdoctor-dummy-extra)" = "1 1" ] || fail "not both packages went back"
ok

NOW='half a set'
rm "$(find $STORE/packages -name '*extra-2-1*')"
call Check
is 'not a["can"]["back"] and a["previous"] == ""'
call GoBack sfdoctor-dummy
is 'not r["ok"] and r["error"] == "notoffered"'
[ "$(version sfdoctor-dummy) $(version sfdoctor-dummy-extra)" = "1 1" ] || fail "something was installed"
ok

NOW='listed twice'
# what an update and a Go back leave that were cut off: both versions, the
# one put in last counts
entries() { rpm -q --qf '%{NAME}-%{VERSION} ' sfdoctor-dummy sfdoctor-dummy-extra; }
for v in 2 1; do
    sleep 1 # the database counts in seconds
    rpm -i --force "$D"/sfdoctor-dummy-$v-1.noarch.rpm "$D"/sfdoctor-dummy-extra-$v-1.noarch.rpm
    [ "$(entries | wc -w)" = 4 ] || fail "not twice: $(entries)"
    cp "$D"/sfdoctor-dummy-$v-1.noarch.rpm "$D"/sfdoctor-dummy-extra-$v-1.noarch.rpm $STORE/incoming/
    call Check
    is "a['reason'] == 'files' and a['installed'] == '$v' and a['can']['repair']"
    change Repair sfdoctor-dummy
    is "r['result']['ok'] and a['state'] in ('fine', 'step') and a['installed'] == '$v'"
    [ "$(entries)" = "sfdoctor-dummy-$v sfdoctor-dummy-extra-$v " ] || fail "$(entries)"
done
ok

NOW='repair while the doctor is updated'
echo broken > /usr/share/sfdoctor-dummy/a
call Check
start=$(date +%s)
rpm -U --nodeps --replacepkgs "$D"/sfdoctor-dummy-wait-1-1.noarch.rpm "$RPM" > "$W/update" 2>&1 &
sleep 3
call Repair sfdoctor-dummy
is 'r["ok"]'
n=0
while call Status; python3 -c 'import json,sys; sys.exit(0 if json.load(open(sys.argv[1]))["job"] else 1)' "$W/last"; do
    n=$((n + 1)); [ $n -lt 10 ] || fail "the repair waits for the other installation"; sleep 0.5
done
is 'r["result"]["code"] == "installing" and a["reason"] == "files" and a["can"]["repair"]'
wait $! || { cat "$W/update"; fail "the update does not work"; }
took=$(($(date +%s) - start))
[ $took -ge 10 ] && [ $took -lt 60 ] || fail "the update took $took seconds"
call Status
is 'not r["job"] and a["state"] == "problem" and a["can"]["repair"]'
change Repair sfdoctor-dummy
is 'r["result"]["ok"] and a["state"] in ("fine", "step")'
rpm -e sfdoctor-dummy-wait
ok

NOW=stranger
for m in Status Check 'SwitchOff sfdoctor-dummy'; do
    su -s /bin/sh nobody -c "gdbus call --system --dest org.sfdoctor --object-path /org/sfdoctor --method org.sfdoctor.$m" > "$W/last" 2>&1
    grep -q '"error":"denied"' "$W/last" || fail "$m is not denied"
    ! grep -q addons "$W/last" || fail "$m tells something"
done
su -s /bin/sh nobody -c "python3 - org.sfdoctor" > "$W/last" 2>&1 <<'EOF'
import subprocess, sys
r = subprocess.run(["gdbus", "call", "--system", "--dest", "org.freedesktop.DBus", "--object-path", "/org/freedesktop/DBus",
                    "--method", "org.freedesktop.DBus.RequestName", "org.sfdoctor", "4"], capture_output=True, text=True)
print(r.returncode, r.stderr)
EOF
grep -q 'not allowed to own' "$W/last" || fail "another user can take its name"
marked || fail "it was switched off"
ok

NOW=interrupted
sed -i "/^$MARK\$/d" $T
call Check
is 'a["reason"] == "part"'
touch /run/sfdoctor-dummy-slow
call Repair sfdoctor-dummy
is 'r["ok"] and r["job"]["action"] == "repair"'
sleep 1
systemctl kill -s KILL sfdoctor
sleep 1
rm -f /run/sfdoctor-dummy-slow
[ -e /var/lib/sfdoctor/job.json ] || fail "no job file"
sleep 5
call Status
is 'a["state"] == "problem" and a["reason"] == "interrupted" and a["can"]["repair"] and not r["job"]'
change Repair sfdoctor-dummy
is 'r["result"]["ok"] and a["state"] == "step"'
marked || fail "the line is not back"
ok

NOW=unfit
rpm -U "$D"/sfdoctor-dummy-target-3-1.noarch.rpm
call Check
is 'a["state"] == "problem" and a["reason"] == "update"'
change Repair sfdoctor-dummy
is 'not r["result"]["ok"] and r["result"]["code"] == "unfit" and a["reason"] == "unfit" and a["text"] == "The line does not fit."'
change SwitchOff sfdoctor-dummy
is 'r["result"]["ok"] and a["state"] == "off"'
rpm -U --oldpackage "$D"/sfdoctor-dummy-target-1-1.noarch.rpm
change SwitchOff sfdoctor-dummy
is 'a["state"] == "off"'
! marked || fail "the line is still there"
ok

NOW='no restart words'
rpm -qp --scripts "$RPM" > "$W/last"
! grep -iE 'reboot|lipstick|pulseaudio' "$W/last" || fail "in its scripts"
ok

NOW=leave
rpm -e sfdoctor > "$W/last" 2>&1 || fail "it cannot be removed"
quiet "$W/last" || fail "the removal says something"
marked || fail "the line is not back"
running || fail "the service does not run"
for f in /var/lib/sfdoctor $STORE /usr/bin/sfdoctor /etc/systemd/user/post-user-session.target.wants/sfdoctor-check.timer; do
    [ ! -e $f ] && [ ! -L $f ] || fail "$f is still there"
done
[ -f /usr/share/sfdoctor/addons.d/sfdoctor-dummy.json ] || fail "it took a file of the dummy"
rpm -e sfdoctor-dummy sfdoctor-dummy-extra sfdoctor-dummy-target || fail "the dummy cannot be removed"
ok
echo "all fifteen passed"
