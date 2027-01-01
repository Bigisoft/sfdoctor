import QtQuick 2.6
import Sailfish.Silica 1.0
import "Texts.js" as Texts

Page {
    id: page

    property string addonId
    readonly property var found: Texts.find(app.report, addonId)
    // the last one known: it stays on the screen while the page closes
    property var addon: ({ name: "", state: "", reason: "", text: "", files: [], installed: "", previous: "", copy: "",
                           step: "", desc_error: "", unchecked: "", off_hint: "", off_units: false, can: {}, after: {}, why: [] })
    readonly property string os: app.report ? app.report.os : ""
    readonly property bool lookOnly: !!app.report && app.report.look_only
    readonly property bool working: app.job !== null || waiting
    readonly property string refusedNow: app.job !== null || addon.why.length === 0 ? "" : Texts.refusal(addon.why[0], "")
    readonly property bool gone: addon.state === "gone"
    readonly property bool unfit: addon.reason === "unfit"

    property bool waiting: false     // a button was tapped, its change has not ended
    property bool started: false     // the helper has said that it does it
    property string said: ""         // how the last change of this page ended, or why it did not start
    property bool worked: false
    property bool closing: false

    // what forbids a change can have passed meanwhile
    readonly property bool inView: status === PageStatus.Active && Qt.application.active
    onInViewChanged: if (inView) app.refresh()
    Timer {
        interval: 5000
        repeat: true
        running: page.inView && page.refusedNow !== "" && !page.working
        onTriggered: app.refresh()
    }

    onFoundChanged: take()
    Component.onCompleted: take()

    function take() {
        if (found)
            addon = found
        else if (app.report && !closing) {   // "Forget it"
            closing = true
            leave.start()
        }
    }

    Connections {
        target: app
        onAnswered: {   // r
            if (!page.started || r.job || !r.result)
                return
            page.waiting = page.started = false
            var mine = Texts.find(r, page.addonId)
            page.worked = r.result.ok
            page.said = Texts.result(r.result, mine ? mine.step : "", mine ? mine.installed : "")
        }
    }

    Timer {   // not while the stack is still moving
        id: leave
        interval: 50
        repeat: true
        onTriggered: {
            if (pageStack.busy)
                return
            stop()
            if (page.status === PageStatus.Active)
                pageStack.pop()
        }
    }

    function act(method, what) {
        said = ""
        worked = false
        waiting = true
        started = false
        app.act(method, [app.text(what || addonId)], function (why) {
            said = why
            started = why === "" && method !== "Forget" && method !== "Dismiss"   // those leave nothing to wait for
            waiting = started
        })
    }

    RemorsePopup { id: remorse }

    TextMetrics {   // the header would cut a long name at its beginning
        id: name
        font.pixelSize: Theme.fontSizeLarge
        font.family: Theme.fontFamilyHeading
        elide: Text.ElideRight
        elideWidth: page.width - 2 * Theme.horizontalPageMargin - Theme.itemSizeSmall   // the dots of the page stack
        text: app.plain(page.addon.name)
    }

    SilicaFlickable {
        anchors.fill: parent
        contentHeight: column.height + Theme.paddingLarge

        Column {
            id: column
            width: parent.width
            spacing: Theme.paddingLarge

            PageHeader { title: name.elidedText }

            // 1. what is wrong
            Words { text: Texts.problem(page.addon, page.os) }
            Words {
                small: true
                text: page.unfit ? Texts.unfit(page.os) : ""
            }
            Words {
                small: true
                text: Texts.descriptionLine(page.addon.desc_error)
            }
            Words {
                small: true
                text: Texts.uncheckedLine(page.addon.unchecked)
            }
            Words {
                small: true
                text: page.lookOnly ? Texts.refusal("look-only", "") : ""
            }

            // 2. put it right
            Button {
                visible: !!page.addon.can.repair
                anchors.horizontalCenter: parent.horizontalCenter
                preferredWidth: page.unfit ? Theme.buttonWidthSmall : Theme.buttonWidthLarge
                enabled: !page.working && page.refusedNow === ""
                text: page.unfit ? qsTr("Try again") : qsTr("Repair")
                onClicked: page.act("Repair")
            }
            Words {
                small: true
                text: !page.addon.can.repair ? "" : page.refusedNow !== "" ? page.refusedNow : page.unfit ? "" : Texts.repairHint(page.addon.after.repair)
            }
            Column {   // it takes the package, and there is none
                visible: page.addon.reason === "files" && !page.addon.can.repair && !page.lookOnly
                width: parent.width
                spacing: Theme.paddingLarge
                Words {
                    text: qsTr("No copy of version %1 is saved, so it cannot be installed again from here.").arg(app.plain(page.addon.installed))
                }
                Words {
                    small: true
                    text: page.addon.copy === "wrong" || page.addon.copy === "absent" ? Texts.noCopy(page.addon) : ""
                }
                Button {
                    visible: !!page.addon.can.fetch
                    anchors.horizontalCenter: parent.horizontalCenter
                    preferredWidth: Theme.buttonWidthLarge
                    enabled: !page.working
                    text: qsTr("Fetch the copy now")
                    onClicked: page.act("FetchCopy")
                }
            }
            Column {
                visible: page.gone && !page.lookOnly
                width: parent.width
                spacing: Theme.paddingLarge
                Button {
                    visible: !!page.addon.can.again
                    anchors.horizontalCenter: parent.horizontalCenter
                    preferredWidth: Theme.buttonWidthLarge
                    enabled: !page.working && page.refusedNow === ""
                    text: qsTr("Install again")
                    onClicked: page.act("InstallAgain")
                }
                Button {
                    anchors.horizontalCenter: parent.horizontalCenter
                    preferredWidth: Theme.buttonWidthLarge
                    enabled: !page.working
                    text: qsTr("Forget it")
                    onClicked: page.act("Forget")
                }
                Words {
                    small: true
                    text: page.addon.can.again ? page.refusedNow : ""
                }
            }

            // 3. how the change went
            BusyIndicator {
                visible: page.working
                running: page.working
                anchors.horizontalCenter: parent.horizontalCenter
                size: BusyIndicatorSize.Medium
            }
            Words {
                small: true
                text: app.job && app.job.addon !== page.addonId && app.job.action !== "restart"
                      ? Texts.refusal("busy", (Texts.find(app.report, app.job.addon) || { name: "" }).name) : ""
            }
            Item {
                visible: page.said !== "" && !page.working
                width: parent.width
                height: outcome.height
                StateGlyph {
                    id: outcomeGlyph
                    x: Theme.horizontalPageMargin
                    y: (Theme.fontSizeMedium * 1.3 - height) / 2
                    kind: page.worked ? "fine" : "problem"
                }
                Label {
                    id: outcome
                    anchors {
                        left: outcomeGlyph.right
                        leftMargin: Theme.paddingLarge
                        right: parent.right
                        rightMargin: Theme.horizontalPageMargin
                    }
                    wrapMode: Text.Wrap
                    color: Theme.highlightColor
                    textFormat: Text.PlainText
                    text: page.said
                }
            }
            Column {
                visible: page.addon.step !== "" && !page.working && !page.gone
                width: parent.width
                spacing: Theme.paddingLarge
                readonly property bool possible: !!app.report && app.report.restart.indexOf(page.addon.step) >= 0 && !page.lookOnly
                id: step
                Words { text: Texts.stepText(page.addon.step) }
                Button {
                    visible: step.possible
                    anchors.horizontalCenter: parent.horizontalCenter
                    preferredWidth: Theme.buttonWidthLarge
                    text: page.addon.step === "sound" ? qsTr("Restart sound") : qsTr("Restart home screen")
                    onClicked: page.act("Restart", page.addon.step)
                }
                Words {
                    small: true
                    text: step.possible || page.lookOnly ? "" : Texts.noRestart(page.addon.step, !!app.report && app.report.utilities)
                }
                Button {   // nobody would notice that it is done
                    visible: !!page.addon.can.dismiss
                    anchors.horizontalCenter: parent.horizontalCenter
                    preferredWidth: Theme.buttonWidthLarge
                    text: qsTr("I have done it")
                    onClicked: page.act("Dismiss")
                }
                Button {
                    anchors.horizontalCenter: parent.horizontalCenter
                    preferredWidth: Theme.buttonWidthLarge
                    text: qsTr("Later")
                    onClicked: pageStack.pop()
                }
            }

            // 5. its version
            SectionHeader {
                visible: !page.gone
                text: qsTr("Version")
            }
            VersionRow {
                visible: !page.gone
                name: qsTr("Installed")
                version: Texts.versionLabel(page.addon.installed, page.addon.test_build)
            }
            VersionRow {
                visible: !page.gone
                name: qsTr("Previous")
                version: page.addon.previous !== "" ? page.addon.previous : qsTr("none saved")
            }
            Button {
                visible: !!page.addon.can.back
                anchors.horizontalCenter: parent.horizontalCenter
                preferredWidth: Theme.buttonWidthLarge
                enabled: !page.working && page.refusedNow === ""
                text: qsTr("Go back to %1").arg(app.plain(page.addon.previous))
                onClicked: remorse.execute(qsTr("Going back to %1").arg(app.plain(page.addon.previous)),
                                           function () { page.act("GoBack") }, 5000)
            }
            Words {
                small: true
                text: page.addon.can.back ? page.refusedNow : ""
            }
            Words {
                small: true
                text: !page.gone && page.addon.copy !== "saved" && page.addon.reason !== "files" ? Texts.noCopy(page.addon) : ""
            }

            // 6. off and on
            SectionHeader {
                visible: !page.gone
                text: page.addon.can.on ? qsTr("Switched off") : qsTr("Not using it?")
            }
            Button {
                visible: !!page.addon.can.on
                anchors.horizontalCenter: parent.horizontalCenter
                preferredWidth: Theme.buttonWidthLarge
                enabled: !page.working && page.refusedNow === ""
                text: qsTr("Switch on")
                onClicked: page.act("SwitchOn")
            }
            Button {
                visible: !!page.addon.can.off
                anchors.horizontalCenter: parent.horizontalCenter
                preferredWidth: Theme.buttonWidthLarge
                enabled: !page.working && page.refusedNow === ""
                text: page.addon.reason === "again" ? qsTr("Switch off again") : qsTr("Switch off")
                onClicked: remorse.execute(qsTr("Switching off"), function () { page.act("SwitchOff") }, 5000)
            }
            Words {
                small: true
                text: page.gone ? ""
                    : page.addon.can.off || page.addon.can.on
                      ? (page.refusedNow !== "" ? page.refusedNow : page.addon.can.off ? Texts.offHint(page.addon) : "")
                    : page.lookOnly ? "" : qsTr("It cannot be switched off from here.")
            }
        }
        VerticalScrollDecorator {}
    }
}
