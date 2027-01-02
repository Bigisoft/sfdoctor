import QtQuick 2.6
import Sailfish.Silica 1.0
import Nemo.DBus 2.0
import "Texts.js" as Texts

ApplicationWindow {
    id: app

    // Never name root properties enabled, active, width, ... (silently blanks the app).
    property var report: null            // the helper's last good answer
    property string reportText: ""       // the same, to see whether anything changed
    property bool helperSilent: false    // the last call did not reach it, or it could not check
    property string silence: ""          // why: "helper" (nobody answers), "check" or "denied"
    property int patience: 12            // how often a slow answer is waited for once more
    property bool checking: false
    property var inFlight: ({})          // the calls under way, by method and argument
    property int nowSeconds: 0           // the clock, for "checked ... ago"
    property var firstPage: null
    property string wantedPage: ""       // an add-on's id, from a tap on the notification
    readonly property var job: report ? report.job : null

    signal answered(var r)               // each Status, also when nothing changed

    DBusInterface {
        id: svc
        bus: DBus.SystemBus
        service: "org.sfdoctor"
        path: "/org/sfdoctor"
        iface: "org.sfdoctor"
        signalsEnabled: true
        // which of the two names is called depends on the version of Nemo.DBus
        function changed() { app.refresh() }
        function rcChanged() { app.refresh() }
    }

    // A tap on the notification lands here; D-Bus starts the app for it.
    DBusAdaptor {
        service: "org.sfdoctor.app"
        path: "/"
        iface: "org.sfdoctor.app"
        xml: '<interface name="org.sfdoctor.app"><method name="openPage"><arg name="page" type="s" direction="in"/></method></interface>'
        function openPage(page) {
            app.wantedPage = String(page)
            app.activate()
        }
    }
    Timer {   // once it is known what is there, and no page is moving
        interval: 100
        repeat: true
        running: app.wantedPage !== "" && app.firstPage !== null && app.report !== null && !app.checking
        onTriggered: {
            if (pageStack.busy)
                return
            var id = app.wantedPage
            app.wantedPage = ""
            if (pageStack.depth > 1)
                pageStack.pop(app.firstPage, PageStackAction.Immediate)
            if (Texts.find(app.report, id))
                app.openAddon(id)
        }
    }

    Timer {   // in case the signal at the end of a change does not arrive
        interval: 1500
        repeat: true
        running: app.job !== null
        onTriggered: app.refresh()
    }
    Timer {
        interval: 20000
        repeat: true
        running: Qt.application.active
        onTriggered: app.tick()
    }

    function tick() { nowSeconds = Math.floor(Date.now() / 1000) }

    // for Silica items without a textFormat (buttons, headers): without a "<"
    // a name cannot become rich text
    function plain(s) {
        return String(s === undefined || s === null ? "" : s).replace(/</g, "\u2039")
    }

    // One call to the helper. done(reply) comes for every answer, failed(slow)
    // when there is none: at once when nobody is there, after the bus has lost
    // patience when the helper works on something. The same call is not made
    // twice at a time.
    function call(method, args, done, failed) {
        var key = method + (args.length ? ":" + args[0].value : "")
        if (inFlight[key])
            return
        inFlight[key] = true
        var since = Date.now()
        svc.typedCall(method, args, function (json) {
            inFlight[key] = false
            var r
            try { r = JSON.parse(json) } catch (e) { r = { ok: false, error: "check" } }
            done(r, json)
        }, function () {
            inFlight[key] = false
            if (failed)
                failed(Date.now() - since > 15000)
        })
    }

    function take(r, json) {
        tick()
        checking = false
        patience = 12
        helperSilent = !r.ok && r.error !== "busy"
        silence = helperSilent ? r.error : ""
        if (r.ok && r.addons && json !== reportText) {   // the list keeps its place when nothing changed
            reportText = json
            report = r
        }
        if (r.ok && r.addons)
            answered(r)
    }

    function refresh() {
        call("Status", [], take, function (slow) {
            if (slow && patience > 0) {
                patience -= 1
                refresh()
                return
            }
            checking = false
            silence = "helper"
            helperSilent = true
        })
    }

    function check() {
        checking = true
        // a long check can outlast the patience of the bus: Status waits for it,
        // more than once if need be
        call("Check", [], function (r, json) {
            take(r, json)
            if (!r.ok && r.error === "busy")
                refresh()
        }, refresh)
    }

    function checkWhenOld() {
        tick()
        if (!checking && !job && (!report || nowSeconds - report.checked > 60 || nowSeconds < report.checked))
            check()
    }

    // starts a change; done("") when the helper does it, else with its reason
    function act(method, args, done) {
        call(method, args, function (r) {
            var other = r.job ? Texts.find(report, r.job.addon) : null
            done(r.ok ? "" : Texts.refusal(r.error, other ? other.name : ""))
            refresh()
        }, function (slow) {
            done(slow ? Texts.slowHelper() : Texts.silence("helper"))
            refresh()
        })
    }

    function text(s) { return { "type": "s", "value": s } }

    function openAddon(id) {
        pageStack.push(Qt.resolvedUrl("AddonPage.qml"), { addonId: id })
    }

    initialPage: Component { FirstPage { Component.onCompleted: app.firstPage = this } }
    cover: Qt.resolvedUrl("CoverPage.qml")
    allowedOrientations: defaultAllowedOrientations
}
