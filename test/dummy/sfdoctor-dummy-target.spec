# Stands in for a package of the system whose file an add-on changes. Version 3
# has a file the add-on does not know.
AutoReqProv: no
Name:       sfdoctor-dummy-target
Version:    %{?ver}%{!?ver:1}
Release:    1
Summary:    Test file for Add-on doctor
License:    MIT
BuildArch:  noarch

%description
A test file. Of no use on a phone.

%install
install -d %{buildroot}/usr/share/%{name}
{ echo "version %{version}"; [ "%{version}" = 3 ] || echo anchor; echo end; } > %{buildroot}/usr/share/%{name}/page.conf

%files
%dir /usr/share/%{name}
# changed on purpose, as the real ones are
/usr/share/%{name}/page.conf
