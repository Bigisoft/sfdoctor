package main

import "testing"

// A wrong line here would let somebody else steer what root does.
func TestPhoneTrustsOnlyRootsFiles(t *testing.T) {
	d, err := phone(nil)
	if err == nil {
		t.Error("the data file is not on this machine, and that has to be said")
	}
	if d.Dirs.Desc.Trust != nil || d.UID != 0 || d.Dirs.SelfPackage != "sfdoctor" || d.Dirs.Desc.Self != "sfdoctor" {
		t.Errorf("%+v", d.Dirs)
	}
	if d.StateDir != "/var/lib/sfdoctor" || d.StoreRoot != "/home/.sfdoctor" || d.LookOnly != "/etc/sfdoctor/look-only" {
		t.Errorf("%s %s %s", d.StateDir, d.StoreRoot, d.LookOnly)
	}
	if d.UIDOf != nil || d.Session == nil || d.Session() != nil || d.Withdraw == nil {
		t.Error("nobody is at this machine")
	}
}
