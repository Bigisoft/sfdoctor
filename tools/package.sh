#!/bin/sh
# Builds the packages and tests them installed. Runs in the test container,
# whose first process is systemd (see tools/test.sh package).
set -eu
W=/work
mkdir -p $W/src $W/out
cd /repo/helper
for a in arm64 amd64; do
  GOOS=linux GOARCH=$a CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-s -w -X main.version=0.0.0" -o $W/sfdoctor-$a .
done
CGO_ENABLED=0 go build -trimpath -buildvcs=false -o $W/quietphone ./internal/testbus/quietphone
cd /repo
cp data/org.sfdoctor.* data/sfdoctor* data/platform.json app/sfdoctor.desktop app/org.sfdoctor.app.service app/icon.png \
   update/sfupdate-check update/sfdoctor* $W/src/
cp -r app/qml data/builtin.d $W/src/
for a in aarch64:arm64 x86_64:amd64; do
  cp $W/sfdoctor-${a#*:} $W/src/sfdoctor
  rpmbuild -bb --quiet --target ${a%:*} --define "_topdir $W/build" --define "_sourcedir $W/src" rpm/sfdoctor.spec
done
rpmbuild -bb --quiet --define "_topdir $W/dummy" test/dummy/sfdoctor-dummy-sh.spec
rpmbuild -bb --quiet --define "_topdir $W/dummy" test/dummy/sfdoctor-dummy-wait.spec
for v in 1 2 3; do
  rpmbuild -bb --quiet --define "_topdir $W/dummy" --define "ver $v" test/dummy/sfdoctor-dummy-target.spec
done
for v in 1 2; do
  rpmbuild -bb --quiet --define "_topdir $W/dummy" --define "_sourcedir /repo/test/dummy" --define "ver $v" test/dummy/sfdoctor-dummy.spec
done
rpm -qpl $W/build/RPMS/aarch64/*.rpm
file $W/sfdoctor-arm64 | grep -q 'ARM aarch64.*statically linked' || { echo "not a static program for the phone"; exit 1; }
# the phone's shell tools are BusyBox
mkdir -p $W/busybox /usr/share/sfdoctor-dummy-target && busybox --install -s $W/busybox
printf 'anchor\nend\n' > /usr/share/sfdoctor-dummy-target/page.conf
B=$(command -v busybox)
for step in apply check restore; do PATH=$W/busybox "$B" sh test/dummy/dummy-apply $step; done
[ "$(cat /usr/share/sfdoctor-dummy-target/page.conf)" = "$(printf 'anchor\nend')" ]
rm -r /usr/share/sfdoctor-dummy-target
python3 -W ignore::ResourceWarning update/test_sfupdate_check.py
sh rpm/test-package.sh $W/build/RPMS/x86_64/sfdoctor-*.rpm $W/dummy/RPMS/noarch $W/quietphone
