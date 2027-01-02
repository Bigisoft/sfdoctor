#!/bin/sh
# Builds the tiny packages the reader's and the store's tests use. Run once in
# the test container; the result is committed. Usage: build-fixtures.sh <output folder>
set -eu
OUT=$1
W=$(mktemp -d)
trap 'rm -rf "$W"' EXIT
build() { # version
  cat > "$W/good.spec" <<EOF
Name: good
Version: $1
Release: 1
Summary: test file
License: MIT
BuildArch: noarch
%description
test file
%package extra
Summary: test file
%description extra
test file
%package -n stranger
Summary: test file
%description -n stranger
test file
%install
mkdir -p %{buildroot}/usr/share/good
echo "good $1" > %{buildroot}/usr/share/good/a
echo "extra $1" > %{buildroot}/usr/share/good/b
echo "stranger $1" > %{buildroot}/usr/share/good/c
%files
/usr/share/good/a
%files extra
/usr/share/good/b
%files -n stranger
/usr/share/good/c
EOF
  rpmbuild -bb --quiet --define "_topdir $W/build" --define "_build_id_links none" \
    --define "_buildhost localhost" --define "use_source_date_epoch_as_buildtime 1" "$W/good.spec"
}
SOURCE_DATE_EPOCH=1700000000
export SOURCE_DATE_EPOCH
build 1
build 2
rm -f "$W"/build/RPMS/noarch/stranger-2-*
mkdir -p "$OUT"
cp "$W"/build/RPMS/noarch/*.rpm "$OUT"/
cd "$OUT"
for f in good*.rpm stranger*.rpm; do
  rpm -qp --qf '%{NAME}|%{VERSION}|%{RELEASE}|%{ARCH}|%{SHA256HEADER}|%{SHA1HEADER}\n' "$f" > "${f%.rpm}.want"
done
# the same package with one bit changed in the last byte, and in the header
python3 - <<'EOF'
import re
b = bytearray(open("good-1-1.noarch.rpm", "rb").read())
p = bytearray(b); p[-1] ^= 1
open("flipped-payload.rpm", "wb").write(p)
at = b.rindex(b"test file")          # the description, in the main header
h = bytearray(b); h[at] ^= 1
open("flipped-header.rpm", "wb").write(h)
EOF
