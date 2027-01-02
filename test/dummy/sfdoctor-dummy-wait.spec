# Makes the transaction it is part of take a while, with the lock held.
Name:       sfdoctor-dummy-wait
Version:    1
Release:    1
Summary:    Test package of Add-on doctor: takes its time
License:    MIT
BuildArch:  noarch

%description
Only for rpm/test-package.sh.

%pretrans
sleep 10

%files
