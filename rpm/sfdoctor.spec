# Packs a prebuilt static aarch64 binary: no stripping, no debuginfo, no
# automatic dependency scan (the binary is static Go).
%global debug_package %{nil}
%global __os_install_post %{nil}
%global _build_id_links none
%define _binary_payload w6.xzdio
AutoReqProv: no

Name:       sfdoctor
Version:    %{?ver}%{!?ver:0.0.0}
Release:    1
Summary:    Add-on doctor: checks and repairs the add-ons of this phone
License:    MIT
URL:        https://github.com/Bigisoft/sfdoctor
Requires:   sailfishsilica-qt5
Requires:   libsailfishapp-launcher
Requires:   nemo-qml-plugin-dbus-qt5
Requires:   systemd
# for the shared check for newer versions
Requires:   python3-base
Requires:   glib2
Requires:   dconf

%description
Add-on doctor looks at the add-ons installed on a Sailfish OS phone, says in
one line what is wrong, and repairs it. It can also switch an add-on off and
on, and go back to its version before. A root helper does the work; it is
started when the app asks for it and ends by itself. After a system update the
doctor looks once and tells you only when something is broken.

%install
rm -rf %{buildroot}
install -D -m 755 %{_sourcedir}/%{name} %{buildroot}/usr/bin/%{name}
install -d %{buildroot}/usr/share/%{name}/qml %{buildroot}/usr/share/%{name}/builtin.d
install -m 644 %{_sourcedir}/qml/* %{buildroot}/usr/share/%{name}/qml/
install -m 644 %{_sourcedir}/builtin.d/*.json %{buildroot}/usr/share/%{name}/builtin.d/
install -m 644 %{_sourcedir}/platform.json %{_sourcedir}/icon.png %{buildroot}/usr/share/%{name}/
# descriptions of add-ons: from their own packages, and from the phone's owner
install -d %{buildroot}/usr/share/%{name}/addons.d %{buildroot}/etc/%{name}/addons.d
install -d %{buildroot}/var/lib/%{name}
install -D -m 644 %{_sourcedir}/org.sfdoctor.conf %{buildroot}/usr/share/dbus-1/system.d/org.sfdoctor.conf
install -D -m 644 %{_sourcedir}/org.sfdoctor.service %{buildroot}/usr/share/dbus-1/system-services/org.sfdoctor.service
install -D -m 644 %{_sourcedir}/%{name}.service %{buildroot}/usr/lib/systemd/system/%{name}.service
install -D -m 644 %{_sourcedir}/%{name}-check.service %{buildroot}/usr/lib/systemd/user/%{name}-check.service
install -D -m 644 %{_sourcedir}/%{name}-check.timer %{buildroot}/usr/lib/systemd/user/%{name}-check.timer
install -D -m 644 %{_sourcedir}/%{name}.desktop %{buildroot}/usr/share/applications/%{name}.desktop
# opens the app when its notification is tapped
install -D -m 644 %{_sourcedir}/org.sfdoctor.app.service %{buildroot}/usr/share/dbus-1/services/org.sfdoctor.app.service
install -D -m 755 %{_sourcedir}/sfupdate-check %{buildroot}/usr/libexec/%{name}/sfupdate-check
install -D -m 644 %{_sourcedir}/%{name}-update.service %{buildroot}/usr/lib/systemd/user/%{name}-update.service
install -D -m 644 %{_sourcedir}/%{name}-update.timer %{buildroot}/usr/lib/systemd/user/%{name}-update.timer
install -D -m 644 %{_sourcedir}/%{name}.repo %{buildroot}/usr/share/sfupdate/repos.d/%{name}

%post
systemctl daemon-reload >/dev/null 2>&1 || :
systemctl --global enable %{name}-check.timer %{name}-update.timer >/dev/null 2>&1 || :
# daily update check: started in the running session (it also takes away an
# update notice right after the update is installed)
if loginctl list-sessions 2>/dev/null | grep -q seat0; then
    systemctl-user daemon-reload >/dev/null 2>&1 || :
    systemctl-user start %{name}-update.timer >/dev/null 2>&1 || :
    systemctl-user start --no-block %{name}-update.service >/dev/null 2>&1 || :
fi

%preun
# the helper of the old version ends, whatever comes next; a step that runs
# comes to its end first
systemctl stop %{name}.service >/dev/null 2>&1 || :
if [ "$1" -eq 0 ]; then
    if loginctl list-sessions 2>/dev/null | grep -q seat0; then
        systemctl-user stop %{name}-check.timer %{name}-check.service \
            %{name}-update.timer %{name}-update.service >/dev/null 2>&1 || :
    fi
    systemctl --global disable %{name}-check.timer %{name}-update.timer >/dev/null 2>&1 || :
    # switches on again what the doctor has switched off and deletes what it
    # has kept, except when something of an add-on could not be put back
    /usr/bin/%{name} leave </dev/null || :
fi

%postun
systemctl daemon-reload >/dev/null 2>&1 || :

%files
%defattr(-,root,root,-)
/usr/bin/%{name}
%dir /usr/share/%{name}
/usr/share/%{name}/qml
/usr/share/%{name}/builtin.d
/usr/share/%{name}/platform.json
/usr/share/%{name}/icon.png
%dir /usr/share/%{name}/addons.d
%dir /etc/%{name}
%dir /etc/%{name}/addons.d
%dir %attr(0755,root,root) /var/lib/%{name}
/usr/share/dbus-1/system.d/org.sfdoctor.conf
/usr/share/dbus-1/system-services/org.sfdoctor.service
/usr/share/dbus-1/services/org.sfdoctor.app.service
/usr/lib/systemd/system/%{name}.service
/usr/lib/systemd/user/%{name}-check.service
/usr/lib/systemd/user/%{name}-check.timer
/usr/share/applications/%{name}.desktop
%dir /usr/libexec/%{name}
/usr/libexec/%{name}/sfupdate-check
/usr/lib/systemd/user/%{name}-update.service
/usr/lib/systemd/user/%{name}-update.timer
%dir /usr/share/sfupdate
%dir /usr/share/sfupdate/repos.d
/usr/share/sfupdate/repos.d/%{name}
