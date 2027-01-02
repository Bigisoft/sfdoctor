# Says that there is a shell, on test machines whose own packages rpm does not
# know. Without it every package with a script counts as not fitting.
AutoReqProv: no
Name:       sfdoctor-dummy-sh
Version:    1
Release:    1
Summary:    Stand-in for the shell's package
License:    MIT
BuildArch:  noarch
Provides:   /bin/sh

%description
For the package test only.

%files
