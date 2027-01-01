# A harmless add-on for the package test: it changes one line of the target's
# file and runs a service that sleeps. Two packages, to have a group.
AutoReqProv: no
Name:       sfdoctor-dummy
Version:    %{?ver}%{!?ver:1}
Release:    1
Summary:    Test add-on for Add-on doctor
License:    MIT
BuildArch:  noarch

%description
A test add-on. Of no use on a phone.

%package extra
Summary:    Second package of the test add-on

%description extra
Second package of the test add-on.

%install
install -D -m 755 %{_sourcedir}/dummy-apply %{buildroot}/usr/libexec/%{name}/dummy-apply
install -D -m 644 %{_sourcedir}/%{name}.json %{buildroot}/usr/share/sfdoctor/addons.d/%{name}.json
install -d %{buildroot}/usr/share/%{name} %{buildroot}/usr/share/sfupdate/repos.d %{buildroot}/usr/lib/systemd/system
echo "version %{version}" > %{buildroot}/usr/share/%{name}/a
echo "version %{version}" > %{buildroot}/usr/share/%{name}/extra
echo "%{name} nobody/%{name} Dummy of the registry" > %{buildroot}/usr/share/sfupdate/repos.d/%{name}
cat > %{buildroot}/usr/lib/systemd/system/%{name}.service <<EOF
[Unit]
Description=Test service of Add-on doctor
[Service]
ExecStart=/bin/sleep infinity
Restart=on-failure
[Install]
WantedBy=multi-user.target
EOF

%post
systemctl daemon-reload >/dev/null 2>&1 || :
/usr/libexec/%{name}/dummy-apply apply >/dev/null 2>&1 || :
if [ "$1" -eq 1 ]; then
    systemctl enable --now %{name}.service >/dev/null 2>&1 || :
else
    systemctl try-restart %{name}.service >/dev/null 2>&1 || :
fi

%triggerin -- sfdoctor-dummy-target
/usr/libexec/%{name}/dummy-apply apply >/dev/null 2>&1 || :

%preun
if [ "$1" -eq 0 ]; then
    systemctl disable --now %{name}.service >/dev/null 2>&1 || :
    /usr/libexec/%{name}/dummy-apply restore >/dev/null 2>&1 || :
fi

%files
%dir /usr/libexec/%{name}
/usr/libexec/%{name}/dummy-apply
/usr/share/sfdoctor/addons.d/%{name}.json
/usr/share/sfupdate/repos.d/%{name}
/usr/lib/systemd/system/%{name}.service
%dir /usr/share/%{name}
/usr/share/%{name}/a

%files extra
/usr/share/%{name}/extra
