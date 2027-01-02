# Phone facts

Read on 2027-01-01 on a Jolla Phone 2026 with Sailfish OS 5.2.0.23 (aarch64). Read-only. User names, addresses and device identifiers are left out. Numbers match Task 1 of the 0.1 plan.

| # | Result |
|---|---|
| F1 | rpm 4.16.1.3. `SHA256HEADER` has a value for every registered add-on. |
| F2 | No two installed packages of the add-ons share a source package today: the keyboard's language packages are not installed. |
| F3 | `rpm -V` prints nothing for nine of eleven add-ons. sfeq: `S.5....T.    /usr/share/jolla-settings/entries/sfeq.json`. sftorch: `S.5....T.    /usr/share/jolla-settings/entries/sftorch.json`. Both are changed on purpose by sfmenu. |
| F4 | Registry lines are `<package> <owner>/<repo> <shown name>`, files owned by root, mode 644. |
| F5 | dbus-daemon 1.16.2. `/usr/share/dbus-1/system.d`, `/etc/dbus-1/system.d` and `/usr/share/dbus-1/system-services` exist and are in use. |
| F6 | systemd 238. Present: `systemctl-user`, `add-oneshot`, `gdbus`, `pactl`, `su`, `runuser` (in `/usr/sbin`; the first reading missed it because that folder was not in its search path). |
| F7 | `/` has 4.1 GB free, `/home` 192 GB free (own encrypted ext4 mount). `/home` is root:root 755. It is a mount of its own, so whoever runs before it is there finds another, empty folder. |
| F8 | `/etc/pki/tls/certs/ca-bundle.crt` exists (link into `/etc/pki/ca-trust`). |
| F9 | `VERSION_ID=5.2.0.23` in `/etc/os-release`, owned by a `sailfish-version` package. No `/tmp/os-update-running` in normal use. |
| F10 | The owner of `org.nemomobile.lipstick` on the session bus is a process in `lipstick.service` (user unit, `Type=notify`). `InvocationID` and `ActiveEnterTimestampMonotonic` are readable. Root may use the user's session bus: its configuration has `<allow user="root"/>`, and `GetConnectionUnixProcessID` for `com.jolla.lipstick` answers root. |
| F11 | The socket `$XDG_RUNTIME_DIR/pulse/native` exists; its process is in `pulseaudio.service` (user unit). `sfeq.service` depends on it. `appsupportaudio-spawn.service` is active and has no `PartOf` or `BindsTo`, so it does not follow a sound restart by itself. |
| F12 | In silence every sink is `SUSPENDED` and there are no source outputs. While music plays: not read yet. |
| F13 | `get_call_state` answers `"none" "normal"` without a call. During a call: not read yet. |
| F14 | `NameHasOwner` for `org.freedesktop.PackageKit` answers false while idle and does not start it. `/var/lib/rpm/.rpm.lock` exists, empty. Database path `/var/lib/rpm`, backend `ndb`. |
| F15 | `Nemo.DBus` is present and its type file names `SystemBus`. |
| F16 | The session on `seat0` belongs to user id 100000. `UID_MIN` in `/etc/login.defs` is 100000. Older phones may use another id. The `users` group id is 100. |
| F17 | Sandboxed apps get a filtered system bus through permission files. Whether an unlisted name is refused: not proven yet. |
| F18 | `_pkgverify_level` is `digest`, flags `0x0`. |
| F19 | `GetServices` gives `Type` and `State`; Wi-Fi in use shows `wifi` and `online`. |
| F20 | No `MediaTransport1` without headphones. With headphones: not read yet. |
| F21 | `/usr/sbin`, `/usr/libexec` and `/usr/bin` are root:root 755 and no links. `sfbar-apply`, `sfmenu-apply` and `sfvolume-ringtone` are root 755 and know `check`. |

## Decisions

- Digest: `SHA256HEADER`.
- Store: `/home/.sfdoctor`.
- Bus policy in `/usr/share/dbus-1/system.d`, activation in `/usr/share/dbus-1/system-services`.
- Fetching copies by itself is possible (F1, F8).
- Restart buttons can be offered (F10, F11).
- Still open, to be read on the phone before Phase C: F12 with music, F13 in a call, F17, F20 with headphones. Until then "unknown" counts as busy.
- Also to be read: whether, after Switch off of the Equalizer and a new start of the sound service, music plays on the phone's own output and not on `sink.sfeq`.
