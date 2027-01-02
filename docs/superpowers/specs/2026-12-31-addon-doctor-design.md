# Add-on doctor: design

Date: 2026-12-31. Working name of the package and repository: `sfdoctor`. Shown name: "Add-on doctor".
Status: approach and screens approved by the owner; this document fixes the behaviour for version 0.1.
Pictures of the approved screens: `doctor-mockups/index.html` and `mockups.png` (kept outside this repository; copy them to `docs/mockups/` in Task 2 of the plan).

## 1. Intent

The phone (Jolla Phone 2026, Sailfish OS 5.2.0.23, aarch64) carries about a dozen home-made add-ons. Each is an RPM package from a GitHub release. Several of them change files that belong to Jolla (home screen, top menu, sound tables) and put their change back by themselves after a system update. When that fails, nobody tells the user: the bar is simply gone, or the volume has 11 steps again. Today the only check is a script that has to be started from a PC.

Add-on doctor is a small app on the phone that answers three questions in plain words:

1. Does every add-on work right now?
2. If not, what is wrong, and can it be put right with one tap?
3. If an add-on does not fit this Sailfish version any more, how do I get Jolla's own behaviour back without losing my settings?

## 2. Goals

- One sentence on the first page: "Everything works" or "1 add-on needs repair", and when that was checked.
- One line per add-on. Problems first with a one-line reason, then switched-off ones, then the fine ones.
- A page per add-on: what is wrong, Repair (only when needed), installed and previous version with "Go back to X", Switch off and Switch on.
- A check when the app is opened and once after each system update. A notification only when something is wrong.
- Changes only when the user taps. Never a phone restart. A restart of the home screen or of the sound is offered, explained, and happens only when the user taps it.
- Honest about misfits: "does not fit this Sailfish version", with Switch off as the way out.
- A saved copy of the installed package and of the one before it, per add-on, bounded in size.
- Nothing about a particular add-on in the program code. What the app knows about an add-on comes from the package database, the update registry and a small description file. Add-ons released without a description get one from the doctor's own package, openly, and an add-on's own description always wins.
- No battery cost while nothing happens: no process stays running, no polling.

## 3. Non-goals for 0.1

- Installing new versions. The existing update notice (`sfupdate-check`) keeps doing that job; the doctor never fetches anything that is not already installed on this phone (section 10 explains why this is also the main safety property).
- Removing add-ons.
- The two hand-made system changes for music during app calls (the App Support sound plug-in patch and the sound policy rulebook). They are not packages, one of them needs a phone restart, and they stay with the PC script.
- The Android side of the watch bridge beyond "its service runs" (the service installs its Android part itself).
- Translations. Texts are English, like the other add-ons.
- A place in SailfishOS:Chum or the Jolla Store.

Later list (not in 0.1): update to the newest release from the add-on page; "Save a copy on mobile data" switch; self-repair of the doctor by reinstalling itself; a check of Android parts through App Support; a `sfvolume-tables check` command in the Volume add-on; descriptions shipped by every add-on, after which the built-in ones are deleted; Cancel for a running download.

## 4. Constraints

- Sailfish OS 5.2.0.23, aarch64, systemd, Qt 5.6 QML with Silica, busybox userland (no `timeout`, no `grep --include`), PackageKit and rpm 4.16 present. The journal is very short, so nothing may depend on reading it.
- Release assets are named `<name>-<version>-<release>.<arch>.rpm`, each with a `.rpm.sha256` file; the GitHub API also gives a `sha256:` digest per asset. Packages are not GPG signed.
- Two add-ons are private (no download possible). Test builds have versions like `0.0.0.<date>`, which sort below every release.
- One add-on consists of several packages that must be installed in one transaction (the keyboard and its language packages).
- Package scriptlets of the add-ons never restart the sound service or the home screen, and the doctor must keep it that way. The equalizer module must never be unloaded from the running sound service (that crashes it).
- A system update runs the add-ons' rpm triggers; their result is not reported anywhere.
- Rules of the owner: nothing hard-coded (discover at run time, fail safe), first screen short, details on their own pages, never a phone restart.
- Public repository: no private data in it (no addresses, passwords, names of private repositories).

## 5. Approaches considered

### A. Own small app with a root helper (chosen)

A QML app plus a small root helper, in its own public repository, released like the other add-ons.

- For: works without a PC; can notify after an update; one job, one screen; its release cycle is independent; a broken Pulse cannot take the repair tool down with it.
- Against: one more package that installs packages as root, so it needs the most careful security design of all add-ons (section 10); one more icon.

### B. A page in Pulse

- For: no new package; Pulse already has a root helper and a bus interface.
- Against: Pulse's helper runs all the time and answers every program of the user on the session bus, by design. Giving that interface "install a package" is a much bigger risk than a helper that only exists for a few seconds on demand. Pulse is itself one of the patients: if its package is damaged, the repair page is gone too. And the owner asked that Pulse does not grow into a crowded app.

### C. A better PC script

- For: no new code on the phone; the script exists and is proven.
- Against: needs the PC and the same network; cannot notify; the user sees a terminal log, not a sentence. It stays as the fallback until the doctor has proven itself, and for the non-goals above.

## 6. Parts

| Part | Runs as | When | Purpose |
|---|---|---|---|
| App `sailfish-qml sfdoctor` (pure QML, Silica, `Nemo.DBus`) | the user | when opened | the approved screens |
| Helper `/usr/bin/sfdoctor` (Go, static) | root | started by the system bus on the first call, exits after 60 s without work | checks, repairs, saved copies |
| `sfdoctor after-boot` (same binary) | the user | once per session start, 2 minutes after the session is up, from a user timer | finds out whether the system changed, asks the helper for a check, posts the notification |
| `sfdoctor withdraw` (same binary) | the user | started by the helper after a check that found nothing wrong | takes the notification away |
| `sfdoctor leave` (same binary) | root | when the doctor's package is removed | switches everything on again that it switched off |
| Data in `/usr/share/sfdoctor/` | - | read by the helper | platform description, built-in add-on descriptions |

Language: Go for the helper, QML for the app. Reasons: every other add-on's helper is Go, so the CI recipe, the D-Bus library (`godbus/dbus/v5`) and the test style are already proven on this phone; a static binary has no run-time dependency that a system update could break, which matters for the one tool that must still work right after a system update; a memory-safe language for a root process that reads files from the network. Python is on the phone but changes with system updates and has no D-Bus binding that is guaranteed to be there. C++ with Qt would build in SailfishOS:Chum, but Chum is not a goal, and a root helper in C++ is the wrong trade. Known cost of Go: Chum builds from source and appears to have no Go compiler, so a Chum package would need a rewrite or a vendored toolchain. That is accepted.

## 7. What counts as an add-on, and what the doctor knows about it

### 7.1 Discovery

An add-on is an installed package that has

- a line in the update registry `/usr/share/sfupdate/repos.d/<package>` (`<package> <owner>/<repo> <shown name>`), or
- a description file (7.3) in `/usr/share/sfdoctor/addons.d/` or `/etc/sfdoctor/addons.d/`.

The doctor's own package is left out of the list (its own health is shown differently, section 12).

Packages built from the same source package as an add-on's main package (same `SOURCERPM` in the package database) belong to it. They are checked, saved and installed together, in one transaction. This is how the keyboard's language packages are found without naming them.

### 7.2 What needs no description

For every add-on, from the package database and systemd alone:

- **Files.** `rpm -V --nodeps` per package. A file counts as wrong only when it is missing, its content differs (`5`) or a link points elsewhere (`L`). Changes of time, owner or mode alone do not count. Files marked config or ghost do not count. Directories count only when missing. This removes the differences that are made on purpose in `/var/lib` and in config files without any list of names.
- **Dependencies.** `rpm -V` without `--nodeps` on the package: unmet dependencies mean "does not fit this Sailfish version".
- **Services.** The units a package ships are read from its file list (`/usr/lib/systemd/system/*`, `/usr/lib/systemd/user/*`). A unit is wrong when it is enabled and failed, or enabled, not a one-shot, and not running. A unit that is disabled is the user's choice (Pulse's Startup tab can do that) and is not a problem. User units are judged in the session of the user who asked.
- **Switch off** without a description: stop and disable those units, remember how they were, and put them back at Switch on.
- **Repair** without a description: reinstall the same version when files are wrong; reset and start a unit when it is down.

### 7.3 The description file

A package may ship `/usr/share/sfdoctor/addons.d/<package>.json`. It tells the doctor what the package database cannot know. Format 1:

```json
{
  "format": 1,
  "package": "sfbar",
  "name": "Top bar",
  "watch": ["lipstick-jolla-home-qt5"],
  "claims": [],
  "checks": [
    {
      "id": "patch",
      "kind": "command",
      "run": ["/usr/sbin/sfbar-apply", "check"],
      "problem": "The bar is missing from the home screen.",
      "repair": [["/usr/sbin/sfbar-apply"]],
      "after": "home",
      "unfit": "The bar does not fit this home screen version."
    }
  ],
  "off": { "run": [["/usr/sbin/sfbar-apply", "restore"]], "aside": [], "after": "home", "busy": [] },
  "on":  { "run": [["/usr/sbin/sfbar-apply"]], "after": "home", "busy": [] },
  "reinstall": { "after": "home", "busy": [] },
  "follows": ""
}
```

| Field | Meaning |
|---|---|
| `format` | 1. A higher number than the doctor knows: the file is ignored and the add-on page says "Needs a newer Add-on doctor for its own checks." |
| `package` | Must equal the file name and the package that owns the file. |
| `name` | Shown name; wins over the registry's name. Plain text, at most 40 characters. |
| `watch` | Packages whose update can undo this add-on. Their versions are part of the "did the system change" fingerprint (section 9). |
| `claims` | Files of other packages that this add-on changes on purpose. A content difference in a claimed file is not reported for the owner while the claiming add-on is switched on. A missing file is always reported. |
| `checks[].kind` | `command` (exit status 0 means fine) or `text` (every file matching `files` that contains `select` must contain `require`; Go regular expressions, linear time; file names matching `skip` are left out). A check that cannot run, takes too long, or finds no file with `select` is no "fine": the add-on then shows `Could not be checked`. |
| `checks[].problem`, `unfit` | Plain sentences shown to the user, at most 160 characters. |
| `checks[].repair` | Commands that put it right, tried in order. When the check still fails afterwards, the add-on is shown as not fitting. |
| `after` | `""`, `"home"` or `"sound"`: what must restart before the change shows. The doctor never restarts it on its own. |
| `busy` | Moments at which the action is refused: `recording`, `playback`, `bluetooth_audio`. A phone call refuses every change, always, and so does a call state that cannot be read. |
| `off`, `on` | Commands to run, files to set aside (`aside`: moved into the doctor's store and moved back at Switch on), in addition to the unit handling of 7.2. `off.hint` is a plain sentence for under the button, at most 160 characters, when the usual one is not true. An add-on with a description but without `off` cannot be switched off here, and its page says so. |
| `reinstall` | What a reinstall or Go back needs afterwards and when it is refused. |
| `follows` | `"sound"`: this add-on's user units must be started again after the sound service restarts. |

Rules for every command in a description: an absolute path as first word; the file must belong to the add-on's own package group according to the package database; it and all its parent folders must be owned by root and not writable by anyone else; the remaining words are passed unchanged, there is no shell and no substitution; clean environment, no input, 60 s limit, output kept up to 8 KiB.

There is no way for a description to name a sound module, a system command, a path outside its package (except `claims`, which only silences a finding, and `aside`, which must be files of its own package), or a download address.

### 7.4 Who may supply a description

A description makes the root helper run programs, so it is trusted exactly as much as the package it belongs to, and no more:

1. `/usr/share/sfdoctor/addons.d/<package>.json` counts only when the package database says the file belongs to `<package>` itself. A package that is installed has already run its install scripts as root, so this gives it nothing it did not have.
2. `/etc/sfdoctor/addons.d/<package>.json` (not owned by any package) is for the phone's owner: it must be a regular file owned by root, not writable by others. Meant for private add-ons that ship none.
3. `/usr/share/sfdoctor/builtin.d/<package>.json` belongs to the doctor's package. These are the built-in descriptions for add-ons released before the format existed.

Order: 1 wins over 2, 2 wins over 3. Files are opened without following links, must be regular, root-owned, at most 64 KiB, and are parsed strictly (unknown fields are an error). A file that fails any rule is ignored and the reason is shown on the add-on page ("Its description could not be used: ..."); the generic checks of 7.2 still run.

### 7.5 Built-in descriptions in 0.1 (said openly)

Version 0.1 ships built-in descriptions for the nine public add-ons and the keyboard, because none of them ships its own yet. They are data files, not code, and each becomes dead the moment the add-on ships its own. The two private add-ons are not named in this public repository: they get the generic behaviour of 7.2 until their own packages ship a description (work in their own repositories), and one of them, which has no registry line, appears in the list only from then on.

Platform knowledge (names that Sailfish itself defines and that cannot be found without an anchor) lives in one data file, `/usr/share/sfdoctor/platform.json`: the bus name whose owner is the home screen, the socket whose owner is the sound service, the call-state request, the marker of a running system update, the package manager's bus name, further units that follow the sound service. Each entry is resolved at run time (for example: bus name, to process, to its systemd unit). An entry that cannot be resolved switches the related offer off ("Restart home screen" is then not shown; the text says what to do instead) and never guesses.

## 8. Behaviour per add-on

"Reinstall" means the same version from the saved copy (`rpm -U --replacepkgs`). "Go back" means the saved previous version (`rpm -U --oldpackage`). Both run the package's own install scripts; the last columns say what those do, as read from the packages' spec files today.

| Add-on (package) | Check | Repair | Switch off / Switch on | Go back, reinstall: side effects | Refused when |
|---|---|---|---|---|---|
| Pulse (sfpulse) | files; `sfpulse.service` | reinstall; start service | stop and disable the service; `sfpulse-settings-page restore` / `apply`. What was set per Android app stays as set. | helper restarts (a few seconds without recording); settings page block re-applied | call |
| Top bar (sfbar) | files; `sfbar-apply check` | `sfbar-apply`; reinstall | `sfbar-apply restore` / `sfbar-apply`. Needs home screen restart to show. | patch is taken out and put in again and is "on trial" until the next phone start (its own guard); needs home screen restart to show | call |
| Compact top menu (sfmenu) | files; `sfmenu-apply check` | `sfmenu-apply apply`; reinstall | `sfmenu-apply restore` / `apply`. Needs home screen restart. | triggers re-apply; nothing restarts | call |
| Volume (sfvolume) | files; `sfvolume-ringtone check`; text check: every media volume table has 64 levels; `sfvolume-bt.service` | `sfvolume-tables apply`, `sfvolume-ringtone apply`; reinstall; start service | `sfvolume-tables restore`, `sfvolume-ringtone restore`, stop and disable the service / the reverse. Tables take effect when the sound service next starts. | Bluetooth volume service restarts and sends the level to connected headphones once more (volume may jump) | call, Bluetooth audio connected |
| Equalizer (sfeq) | files; `sfeq.service` (user); `sfeq-bt-forget.path` | reinstall; start service | `sfeq-session stop` (moves streams off the equalizer), disable the units / the reverse and `sfeq-session start`. Only its service moves streams to the equalizer, so after the next start of the sound service its module is loaded again but unused; its changes for app calls stay until it is removed, and the hint says so. Setting its sound config files aside, so that the next start of the sound service is Jolla's own, is added only after the phone test (section 13). The loaded module is never touched: it stays, unused. | its session service restarts; if the plug-in changed, the new one is loaded beside the old and streams move (short break in sound) | call, recording, playback, Bluetooth audio connected |
| Flashlight (sftorch) | files; `sftorch.service` | reinstall; start service | stop and disable the service (this puts the power key back), `sftorch restore` / start | service restarts; a lit flashlight may go out | call |
| Alarm keys (sfalarmkeys) | files; service | reinstall; start | stop and disable / enable and start | service restarts | call |
| Wallhaven (sfwallhaven) | files; user service | reinstall; start | stop in the session and disable for all users / reverse | service restarts | call |
| Watch bridge (sfbridge) | files; service | reinstall; start (the service then puts its Android part right itself, once App Support runs) | stop and disable / reverse. The Android part stays installed and idle. | service restarts and re-checks its Android part | call |
| Parrotfish Keyboard (parrotfish-keyboard and its language packages) | files of all its packages | reinstall all in one transaction | not offered in 0.1 (the page says: "Choose another keyboard in Settings > Text input.") | the keyboard service restarts | call |
| Private add-ons | files; their units | reinstall from a copy put on the phone by hand; start | units only, until they ship a description | as their scripts say | call |

Things the doctor can never do, by construction: unload a sound module, restart the phone, restart the sound service or the home screen as a side effect, run a program that is not part of the add-on's own package, install a package that was never installed on this phone.

## 9. States, timing and exact texts

### 9.1 When a check runs

- **Opened:** every time the first page becomes visible and the last check is older than 60 seconds; and from the pull-down "Check again".
- **After a system update:** `sfdoctor-check.timer` (user unit, part of the session start, fires once, 2 minutes after it was started) runs `sfdoctor after-boot`. It reads the fingerprint the helper stored at the last check (`/var/lib/sfdoctor/fingerprint`, readable by everyone; the rest of that folder is root only) and compares it with now: `VERSION_ID` of `/etc/os-release` plus name, version and install time of every package named under `watch`. Equal: exit at once, the helper is not even started. Different: wait until the home screen unit is active (bounded: at most 10 minutes; if a system update marker exists, or the home screen does not come up, give up and try at the next session start), ask the helper for a check, and post one notification if something is wrong.
- Never on a timer otherwise. No daily run.

### 9.2 Add-on states

| State | Shown in group | First page line | Counts as problem |
|---|---|---|---|
| `problem` | 1 | reason (below) | yes |
| `gone` | 1 | "No longer installed" | yes |
| `step` | 2 | "Restart the home screen to finish" / "Restart the sound to finish" | no |
| `unknown` | 3 | "Could not be checked" (a check could not run, or its description does not count) | no, but never "Everything works" |
| `off` | 4 | "Switched off by you" (also when the state was lost and all its units are off) | no |
| `fine` | 5 | (name only) | no |

Within a group: alphabetical by shown name.

### 9.3 First page

- Header: `Add-on doctor`
- Sentence: `Everything works` / `1 add-on needs repair` / `%n add-ons need repair` / `1 step is left` / `%n steps are left` / `1 add-on could not be checked` / `%n add-ons could not be checked` / `Checking...` / `Could not check`
- Under it: `%n add-ons, checked just now` / `... checked %n minutes ago` / `... checked today at %time` / `... checked on %date` / `Checked after the system update` (when the last check was that one). With `Could not check`, by what went wrong: `Add-on doctor's own helper does not answer. Install Add-on doctor again.` / `The package database gives no answer. Try again in a minute.` / `Only the person using the phone can ask Add-on doctor.` A helper that is only slow is waited for (`Checking...`), at most about five minutes.
- Pull-down: `Check again`, `Settings`
- One-line reasons:
  - `Some of its files are changed or missing`
  - `The update replaced a file it needs` (a described check fails and the fingerprint changed since this add-on was last fine)
  - `A part of it is not in place` (the same without a system change)
  - `Its background service is not running`
  - `Does not fit this Sailfish version`
  - `Switched on again by an update` (state was off, its checks pass again)
  - `The last repair was interrupted`
  - `No longer installed`

### 9.4 Add-on page

Top to bottom, each block only when it applies:

1. What is wrong: the description's `problem` sentence, or the generic one:
   - `Some of its files are changed or missing: %1` (up to three file names, then `and %n more`)
   - `Its background service is not running.`
   - `It needs parts that this Sailfish version (%1) does not have. It was made for an older version.`
   - `It is no longer installed. A system update or another program removed it.`
   - Fine: `Nothing is wrong.`
   - Not checked: `Could not be checked.` and `One of its checks gave no answer: %1`
2. Button `Repair`. Under it: `Takes a few seconds.` plus, by `after`: `It shows again after the home screen restarts, and you choose when.` / `It takes effect after the sound restarts, and you choose when.`
   - When Repair needs a copy that is not there: no button; `No copy of version %1 is saved, so it cannot be installed again from here.` and, for a public add-on, button `Fetch the copy now`.
   - Not fitting: no Repair; `This add-on does not fit Sailfish OS %1. Until a new version of it comes out you can switch it off.` and button `Try again` (small) next to `Switch off`.
   - `gone`: buttons `Install again` and `Forget it`.
3. Refusals, in place of the action's hint: `Not now: a call is active.` / `Not now: something is recording.` / `Not now: music is playing. Pause it first.` / `Not now: Bluetooth headphones are connected. Disconnect them first.` / `Not now: the phone is installing something else. Try again in a minute.` / `Not now: Add-on doctor is busy with %1.` / `Not now: I cannot tell whether sound is in use.` / `Not now: I cannot tell whether a call is active.`
4. After a change: check mark, `Repaired.` / `Repaired. One step is left.` / `Switched off.` / `Switched on.` / `Went back to %1.` / `That did not work: %1` (one sentence from the table in section 11).
   - Step home: `Restart the home screen to finish. This closes your open apps. The phone stays on.` Buttons `Restart home screen`, `Later`.
   - Without a restart button (the service was not found): `It cannot be restarted from here.`, for home also the sentence from section 11. Whenever the helper could not notice that the step was done, a button `I have done it` takes the step away.
   - Step sound: `Restart the sound to finish. Sound stops for a few seconds. The phone stays on.` Buttons `Restart sound`, `Later`.
5. Section `Version`: rows `Installed` `%1`, `Previous` `%1` or `none saved`; a test build shows as `test build of %date`. Button `Go back to %1` (with a 5 second undo bar: `Going back to %1`). Under it when the installed copy is missing: `No copy of %1 is saved yet.`
6. Section `Not using it?`: button `Switch off` (5 second undo bar: `Switching off`), under it `Puts Jolla's own files back. Your settings stay.` (the description's `hint` instead, if it has one; `Stops its background service. Your settings stay.` when there is nothing but units to switch off) plus the description's consequence by `after`. When off: section `Switched off`, button `Switch on`. When not possible: the sentence from 7.3 or section 8.

### 9.5 Notification

Only after the after-update check, only when at least one add-on is in a problem state, one notification that replaces its predecessor:

- Title: `%1 needs repair` (one) / `%n add-ons need repair`
- Body: `Sailfish OS was updated. Tap to look.`
- Tap opens the app (on the add-on's page when it is one).
- It is taken away when a later check finds no problem, also one in the app.
- When the home screen does not take it, it is sent again every 5 seconds for 2 minutes.

### 9.6 Settings page

- Switch `Check after system updates` (default on; off disables the notification too).
- Switch `Fetch package copies by itself` (default on; only on Wi-Fi, only while the app is open).
- Row `Saved packages` `%1 MB`.
- Section `What was done`: the last 20 changes (`%date  Repaired Top bar`), newest first. Nothing older is kept.

## 10. Security model

The helper installs packages as root. Everything below exists to make sure it can only ever do a short, fixed list of things, whoever asks.

**Interface.** System bus, name `org.sfdoctor`, path `/org/sfdoctor`, interface `org.sfdoctor`. Every method returns one JSON text. Methods: `Status()`, `Check()`, `Repair(addon)`, `SwitchOff(addon)`, `SwitchOn(addon)`, `GoBack(addon)`, `FetchCopy(addon)`, `InstallAgain(addon)`, `Forget(addon)`, `Dismiss(addon)` (takes a step away that cannot be done from here or whose end cannot be noticed; changes nothing on the phone), `Restart(part)`, `SetOption(name, on)`. Signal `Changed()` without content: "ask `Status()` again".

**Who may call.** The bus policy lets only root own the name. The helper asks the bus for the caller's user id on every call and accepts only the user of the active session on the phone's own screen (and root). Sandboxed Sailfish apps and Android apps cannot reach the name at all (to be confirmed on the phone, section 13). That leaves programs the user runs outside a sandbox, which can already do as the user everything short of root.

**What a caller can pass.** `addon` must match `^[a-z0-9][a-z0-9+._-]{0,63}$` and be one of the add-ons the helper found itself. `part` is `home` or `sound`. `name` is one of two option names. There is no parameter that is a path, an address, a version, a command or free text. So the most a hostile caller can do is trigger, for an add-on that is installed, exactly what the buttons do: check, repair, switch off or on, go back to the one saved previous version, restart home or sound when the rules allow it. Every change is written to "What was done", so it cannot happen unseen. Remaining risk, accepted: a hostile program of the user could switch an add-on off or take it back to its previous version (which the user installed themself earlier).

**What gets installed.** Only two kinds of package file ever reach `rpm`:

1. a file whose header digest equals the header digest of the package that is installed right now, as recorded in the phone's own package database, and whose payload digest matches that header; both verified by the helper's own reader before `rpm` sees the file;
2. a file that passed rule 1 at an earlier time (the previous version), stored in a folder only root can enter, whose SHA-256 was recorded then and is checked again before use.

The doctor therefore never puts anything on the phone that was not installed on it before by the user. This is the answer to "what could a compromised GitHub account do": through the doctor, nothing. A replaced release asset does not match the installed package's digest and is thrown away; a deleted asset only means no copy can be fetched. (A hostile new release that the user installs by hand after an update notice is outside the doctor.)

**Download.** Only `https://api.github.com/repos/<owner>/<repo>/releases/tags/v<installed version>`, with owner and repo from the root-owned registry line (pattern-checked), then the asset whose name is exactly `<name>-<version>-<release>.<arch>.rpm`. Redirects only to HTTPS hosts on a short list in `platform.json`. TLS with the system's certificates. Limits: API answer 2 MiB, asset 200 MiB and never more than free space minus 100 MiB, 10 minutes. The SHA-256 must equal the API's digest or the `.rpm.sha256` asset (at least one must exist); then rule 1. Written with exclusive create into `/home/.sfdoctor/tmp`, moved into place only after all checks. No account, no token.

**Copies without a download** (private add-ons, test builds): the owner puts the package file into `/home/.sfdoctor/incoming/` as root. The helper looks there during a check and adopts a file only under rule 1. Nothing else in that folder is touched; adopted or useless files are removed.

**Store.** `/home/.sfdoctor` (root, mode 700), created by the helper, checked at every start: a real folder, owned by root, mode 700; anything else and the store is not used and the first page says so. Because no other user can enter it, there are no link or race tricks to defend against inside it. Per add-on at most two versions (installed and previous; for a multi-package add-on two sets). Total cap 500 MiB: when over, previous versions go first, oldest first. Copies of an add-on that is `gone` are deleted by `Forget it`.

**Running programs.** Fixed arguments, no shell, clean environment, `PATH=/usr/sbin:/usr/bin:/sbin:/bin`, `LC_ALL=C`. `rpm` gets file names only from the store. Commands from descriptions follow 7.3. Programs that must run in the user's session (user units, `pactl`) are started with the session user's ids, never by a shell with a command text.

**Other package operations.** Before any change: no system update marker, no transaction in the package manager, `rpm -U --test` passes. `rpm` then takes its own lock. One job at a time in the helper; a second request gets `busy`.

**Interruption.** Before every step the helper writes `/var/lib/sfdoctor/job.json` (write, sync, rename). The job belongs to the helper, not to the app: closing the app does not stop it. The service is stopped by systemd only after the running step ends (stop timeout 180 s). If the helper starts and finds a job file, the last job did not finish (power loss): it removes temporary files, puts set-aside files into a consistent place (all stay aside when the recorded step of a Switch off is behind that part, else all go back; not in look-only mode), and shows `The last repair was interrupted` for that add-on with Repair available. A package that the database lists twice after a broken transaction is a problem state with Repair = reinstall.

**Looking only.** While the file `/etc/sfdoctor/look-only` exists (only root can create it), the helper checks and reports but refuses every change and fetches nothing. It is how the first install on a phone is done, and a way to keep the doctor as a pure checker.

**Disk and battery.** No process between uses. State is one JSON file with a fixed shape; the history is 20 lines; no log file. The store is capped as above.

**The doctor itself.** It checks its own files in every check; a problem shows as a line above the list: `Add-on doctor itself is damaged. Install it again from its release page.` It does not reinstall itself in 0.1. Removing it (`rpm -e` or the package manager) runs `sfdoctor leave`: everything switched off is switched on again (files moved back, units as they were, the add-ons' own `on` commands), then state and store are deleted. If the helper does not start, the app says so (9.3). The PC script keeps working next to it and remains the last resort.

## 11. Failure handling

| What happens | What the user sees | What the helper does |
|---|---|---|
| No network when a copy is wanted | `No copy of %1 is saved yet.` | nothing; tries again at a later open, at most once per hour |
| No such release or asset (also: the repository is private) | `GitHub shows no package of this version, so no copy can be fetched.` | no retry for this version |
| Digest wrong, not the installed package | `The package on GitHub is not the one installed here, so no copy was saved.` | deletes the download; no retry for this version |
| Not enough space | `Not enough free space to save a copy (%1 MB needed).` | nothing |
| `rpm` refuses (dependency, conflict) | `That did not work: the package could not be installed on this Sailfish version.` | state unchanged; add-on shown as not fitting |
| `rpm` finds the database locked by another installation | `Not now: the phone is installing something else. Try again in a minute.` | nothing was changed; the add-on is not marked as not fitting |
| A repair command fails or the check still fails | `That did not work: it does not fit this Sailfish version.` | remembers "unfit for <version>" until the fingerprint or the add-on's version changes |
| A service does not start | `That did not work: its background service does not start.` | not marked as not fitting |
| The check after a repair cannot run | `It was done, but whether it works could not be checked.` | a step that is left is still shown |
| A command hangs | `That did not work: a step took too long.` | ends the command's process group after its limit (asks first, kills after 10 s) (never `rpm` in the middle of a transaction) |
| Switch off fails halfway | `That did not work: it is partly switched off.` and both buttons `Switch off` and `Switch on` | records which steps ran; either button completes one direction |
| A switched-off add-on is active again | line `Switched on again by an update`, button `Switch off again` | nothing by itself |
| Call state cannot be read | `Not now: I cannot tell whether a call is active.` for every change and both restarts (7.3) | treats "unknown" like a call |
| Package manager cannot be asked | `Not now: the phone is installing something else. Try again in a minute.` for every change | treats "unknown" as installing |
| Sound state cannot be read | `Not now: I cannot tell whether sound is in use.` for anything that touches sound | treats "unknown" as busy for those; other actions go on |
| Home screen or sound unit cannot be found | no restart button; `It cannot be restarted from here.` `Restart the phone's home screen from Settings > Utilities.` (only if that entry exists) and the button `I have done it` | the step can be dismissed |
| Description invalid | `Its description could not be used: %1` | generic checks only |
| The state file is lost | an add-on whose units are all off, or that still has files aside, is shown as (partly) switched off, with `Switch on` | units are put back as enabled and running |
| Helper crashes mid-job | at next open: `The last repair was interrupted` | recovery as in section 10 |
| Store folder unsafe | line above the list: `Saved packages are not available (%1).` | no installs from the store |

## 12. What cannot be promised as approved (stated openly)

1. **Switch off** keeps the package installed and undoes what it does. Jolla's files are back where the add-on has an undo of its own; passive files of the package stay on the phone; the equalizer's module stays loaded, unused, also after the sound service next starts, and its changes for app calls stay; the keyboard cannot be switched off from here. A later update of the system or of the add-on can switch it on again; the doctor reports that and waits for a tap.
2. **Saved copies** exist only where a copy can be had: public release assets identical to what is installed, or a file put on the phone by hand. For private add-ons and test builds there is no automatic copy. "Previous" starts to exist the first time a version changes after the doctor was installed.
3. **After a system update** means: about two minutes after the phone was unlocked and the home screen is up. A home screen that never comes up is the top bar guard's business, not the doctor's.
4. **Top bar:** a repair shows after the home screen restarts, and whether the bar fits a new home screen can turn out only at the next phone start (its guard then takes it out). The doctor reports that at the next check.
5. **Go back** installs the older package; data written by the newer version may not be understood by the older one.
6. **Music during app calls** (two hand-made changes) is outside the doctor.

## 13. What stays unverified until the plan's first tasks

Each has a read-only command in the plan (Task 1) and a named fallback.

- The package database keeps the header digest of installed packages (`SHA256HEADER`); fallback `SHA1HEADER`; if neither, saved copies are matched by name, version, release and build time only and downloads are disabled.
- `rpm` enforces the payload digest at install; the helper verifies it itself either way.
- Real `rpm -V` output of all add-ons shows nothing beyond what the rules of 7.2 and the built-in `claims` explain.
- Sandboxed apps cannot reach `org.sfdoctor` on the system bus; `Nemo.DBus` can use the system bus from QML.
- Where bus policy and activation files must be installed on this dbus version.
- The home screen and sound units can be found from the bus name and the socket; the home screen unit exposes a value that changes at each start (to notice "restart done").
- `pactl list short sinks` shows `RUNNING` only while something plays (also with the equalizer loaded); call state through mce covers app calls.
- A package manager transaction can be seen on the bus without starting the package manager.
- Free space and the right place for the store; whether `/home` is always mounted when the helper runs.
- `rpm -U --replacepkgs` and `--oldpackage` behave as section 8 says for each add-on: proven first on the dummy add-on, then on the least risky real one.
- The equalizer's Switch off (config files set aside while the sound service runs) leaves its own bookkeeping consistent. Until proven on the phone, the built-in description for the equalizer ships without `aside` and with the units only.
- The keyboard's language packages are release assets under the same tag.
