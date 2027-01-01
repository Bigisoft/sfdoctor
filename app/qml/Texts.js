.pragma library

// Every sentence of the app. The helper sends codes only, so that what it says
// can neither be wrong in two places nor be changed by anybody on the way.

function count(n, one, many) {
    return n === 1 ? one : many.replace("%n", n)
}

// the large line on the first page
function sentence(report) {
    if (!report)
        return qsTr("Checking...")
    if (report.problems > 0)
        return count(report.problems, qsTr("1 add-on needs repair"), qsTr("%n add-ons need repair"))
    if (report.steps > 0)
        return count(report.steps, qsTr("1 step is left"), qsTr("%n steps are left"))
    if (report.unknown > 0)
        return count(report.unknown, qsTr("1 add-on could not be checked"), qsTr("%n add-ons could not be checked"))
    return qsTr("Everything works")
}

// why there is no report
function silence(code) {
    switch (code) {
    case "denied": return qsTr("Only the person using the phone can ask Add-on doctor.")
    case "check": return qsTr("The package database gives no answer. Try again in a minute.")
    }
    return qsTr("Add-on doctor's own helper does not answer. Install Add-on doctor again.")
}

function slowHelper() {
    return qsTr("No answer yet: it takes longer than usual.")
}

function couldNotCheck() {
    return qsTr("Could not check")
}

function checkedPart(checked, now) {
    var age = now - checked
    if (age < 60) return qsTr("checked just now")
    if (age < 3600)
        return count(Math.floor(age / 60), qsTr("checked 1 minute ago"), qsTr("checked %n minutes ago"))
    var then = new Date(checked * 1000)
    if (then.toDateString() === new Date(now * 1000).toDateString())
        return qsTr("checked today at %time").replace("%time", Qt.formatTime(then, "hh:mm"))
    return qsTr("checked on %date").replace("%date", Qt.formatDate(then, "d MMM"))
}

// the small line under it
function checkedLine(report, now) {
    if (report.why === "update")
        return qsTr("Checked after the system update")
    var n = count(report.count, qsTr("1 add-on, "), qsTr("%n add-ons, "))
    var age = now - report.checked
    if (age < 60) return report.count === 1 ? n + qsTr("checked just now")
                                            : qsTr("%n add-ons, checked just now").replace("%n", report.count)
    return n + checkedPart(report.checked, now)
}

// something is wrong with the doctor itself
function doctorLine(code) {
    if (code === "damaged")
        return qsTr("Add-on doctor itself is damaged. Install it again from its release page.")
    if (code.indexOf("store:") === 0)
        return qsTr("Saved packages are not available (%1).").arg(code.substring(6))
    return ""
}

// the small line of an add-on in the list
function reasonLine(code) {
    switch (code) {
    case "files": return qsTr("Some of its files are changed or missing")
    case "update": return qsTr("The update replaced a file it needs")
    case "part": return qsTr("A part of it is not in place")
    case "unit": return qsTr("Its background service is not running")
    case "unfit": return qsTr("Does not fit this Sailfish version")
    case "again": return qsTr("Switched on again by an update")
    case "interrupted": return qsTr("The last repair was interrupted")
    case "gone": return qsTr("No longer installed")
    }
    return ""
}

function listLine(addon) {
    switch (addon.state) {
    case "problem": return addon.partly && addon.reason === "part" ? qsTr("It is partly switched off") : reasonLine(addon.reason)
    case "gone": return reasonLine("gone")
    case "step": return addon.step === "sound" ? qsTr("Restart the sound to finish") : qsTr("Restart the home screen to finish")
    case "unknown": return qsTr("Could not be checked")
    case "off": return qsTr("Switched off by you")
    }
    return ""
}

function fileNames(files) {
    if (files.length <= 3)
        return files.join(", ")
    return files.slice(0, 3).join(", ") + " " + qsTr("and %n more").replace("%n", files.length - 3)
}

// the first lines of an add-on's page
function problem(addon, os) {
    if (addon.state === "gone")
        return qsTr("It is no longer installed. A system update or another program removed it.")
    if (addon.state === "unknown")
        return qsTr("Could not be checked.")
    if (addon.state !== "problem")
        return addon.state === "fine" ? qsTr("Nothing is wrong.") : ""
    if (addon.partly)
        return qsTr("It is partly switched off.")
    if (addon.text)
        return addon.text
    switch (addon.reason) {
    case "files": return addon.files.length > 0 ? qsTr("Some of its files are changed or missing: %1").arg(fileNames(addon.files))
                                                : reasonLine("files") + "."
    case "unit": return qsTr("Its background service is not running.")
    case "unfit": return qsTr("It needs parts that this Sailfish version (%1) does not have. It was made for an older version.").arg(os)
    }
    return reasonLine(addon.reason) + "."
}

function unfit(os) {
    return qsTr("This add-on does not fit Sailfish OS %1. Until a new version of it comes out you can switch it off.").arg(os)
}

function descriptionLine(why) {
    if (why === "")
        return ""
    return why === "newer" ? qsTr("Needs a newer Add-on doctor for its own checks.")
                           : qsTr("Its description could not be used: %1").arg(why)
}

// what could not be looked at, next to what the description's own line says
function uncheckedLine(why) {
    return why ? qsTr("One of its checks gave no answer: %1").arg(why) : ""
}

function repairHint(after) {
    var s = qsTr("Takes a few seconds.")
    if (after === "home")
        s += " " + qsTr("It shows again after the home screen restarts, and you choose when.")
    else if (after === "sound")
        s += " " + qsTr("It takes effect after the sound restarts, and you choose when.")
    return s
}

function offHint(addon) {
    var after = addon.after.off
    var s = addon.off_hint ? addon.off_hint
          : addon.off_units ? qsTr("Stops its background service. Your settings stay.")
          : qsTr("Puts Jolla's own files back. Your settings stay.")
    if (after === "home")
        s += " " + qsTr("This shows after the home screen restarts, and you choose when.")
    else if (after === "sound")
        s += " " + qsTr("This takes effect after the sound restarts, and you choose when.")
    return s
}

// why a button does nothing right now
function refusal(code, jobName) {
    switch (code) {
    case "call": return qsTr("Not now: a call is active.")
    case "unknown_call": return qsTr("Not now: I cannot tell whether a call is active.")
    case "recording": return qsTr("Not now: something is recording.")
    case "playback": return qsTr("Not now: music is playing. Pause it first.")
    case "bluetooth_audio": return qsTr("Not now: Bluetooth headphones are connected. Disconnect them first.")
    case "installing":
    case "updating": return qsTr("Not now: the phone is installing something else. Try again in a minute.")
    case "busy": return qsTr("Not now: Add-on doctor is busy with %1.").arg(jobName || qsTr("something else"))
    case "unknown_sound": return qsTr("Not now: I cannot tell whether sound is in use.")
    case "look-only": return qsTr("Add-on doctor is set to only look, so it changes nothing.")
    case "nocopy": return qsTr("The saved copy can no longer be used.")
    case "disk": return qsTr("Not now: nothing can be written to the phone's storage.")
    case "check":
    case "denied": return silence(code)
    case "notoffered": return qsTr("This is no longer possible. Check again.")
    }
    return qsTr("This is not possible.")
}

// how a change ended. version is the one installed now
function result(r, step, version) {
    if (r.ok) {
        switch (r.action) {
        case "repair": return step ? qsTr("Repaired. One step is left.") : qsTr("Repaired.")
        case "off": return qsTr("Switched off.")
        case "on": return qsTr("Switched on.")
        case "back": return qsTr("Went back to %1.").arg(version)
        case "again": return qsTr("Installed again.")
        case "fetch": return qsTr("A copy is saved.")
        }
        return ""
    }
    switch (r.code) {
    case "rpm": return qsTr("That did not work: the package could not be installed on this Sailfish version.")
    case "unfit": return qsTr("That did not work: it does not fit this Sailfish version.")
    case "unit": return qsTr("That did not work: its background service does not start.")
    case "unchecked": return qsTr("It was done, but whether it works could not be checked.")
    case "slow": return qsTr("That did not work: a step took too long.")
    case "partly": return qsTr("That did not work: it is partly switched off.")
    case "stopped": return qsTr("That did not work: it was interrupted.")
    case "installing": return refusal(r.code, "")
    case "restart": return qsTr("That did not work: it could not be restarted.")
    case "offline": return qsTr("That did not work: GitHub cannot be reached.")
    case "wrong": return qsTr("The package on GitHub is not the one installed here, so no copy was saved.")
    case "absent": return noPackage()
    case "space": return qsTr("Not enough free space to save a copy (%1 MB needed).").arg(Math.ceil(r.size / 1048576) + 100)
    }
    return qsTr("That did not work: %1").arg(refusal(r.code, ""))
}

function stepText(part) {
    switch (part) {
    case "home": return qsTr("Restart the home screen to finish. This closes your open apps. The phone stays on.")
    case "sound": return qsTr("Restart the sound to finish. Sound stops for a few seconds. The phone stays on.")
    }
    return ""
}

// the service to restart was not found
function noRestart(part, utilities) {
    var s = qsTr("It cannot be restarted from here.")
    if (part === "home" && utilities)
        s += " " + qsTr("Restart the phone's home screen from Settings > Utilities.")
    return s
}

function noPackage() {
    return qsTr("GitHub shows no package of this version, so no copy can be fetched.")
}

function noCopy(addon) {
    if (addon.copy === "absent")
        return noPackage()
    if (addon.copy === "wrong")
        return qsTr("The package on GitHub is not the one installed here, so no copy was saved.")
    return qsTr("No copy of %1 is saved yet.").arg(versionLabel(addon.installed, addon.test_build))
}

// A test build has its day in its version: 0.0.0.20261231
function versionLabel(version, testBuild) {
    if (!testBuild)
        return version
    var m = /(\d{4})(\d\d)(\d\d)/.exec(version)
    if (!m)
        return version
    return qsTr("test build of %date").replace("%date", Qt.formatDate(new Date(Number(m[1]), m[2] - 1, Number(m[3])), "d MMM yyyy"))
}

// one line of "What was done"
function done(entry) {
    var name = entry.addon, s
    switch (entry.action) {
    case "repair": s = qsTr("Repaired %1"); break
    case "off": s = qsTr("Switched off %1"); break
    case "on": s = qsTr("Switched on %1"); break
    case "back": s = qsTr("Went back with %1"); break
    case "again": s = qsTr("Installed %1 again"); break
    case "forget": s = qsTr("Forgot %1"); break
    case "dismiss": s = qsTr("Took a step of %1 as done"); break
    default:
        s = qsTr("Restarted %1")
        name = name === "sound" ? qsTr("the sound") : qsTr("the home screen")
    }
    s = s.arg(name)
    if (entry.failed)
        s = qsTr("%1: did not work").arg(s)
    return Qt.formatDateTime(new Date(entry.when * 1000), "d MMM hh:mm") + "  " + s
}

function find(report, id) {
    if (report)
        for (var i = 0; i < report.addons.length; i++)
            if (report.addons[i].id === id)
                return report.addons[i]
    return null
}
