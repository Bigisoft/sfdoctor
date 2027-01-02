import QtQuick 2.6
import Sailfish.Silica 1.0
import "Texts.js" as Texts

Page {
    id: page

    property string refused: ""
    readonly property bool known: app.report !== null

    onStatusChanged: if (status === PageStatus.Activating) app.refresh()

    function set(name, on) {
        refused = ""
        app.act("SetOption", [app.text(name), { "type": "b", "value": on }], function (why) { refused = why })
    }

    SilicaFlickable {
        anchors.fill: parent
        contentHeight: column.height + Theme.paddingLarge

        Column {
            id: column
            width: parent.width

            PageHeader { title: qsTr("Settings") }

            TextSwitch {
                automaticCheck: false
                enabled: page.known
                checked: page.known && app.report.options.check_after_updates
                text: qsTr("Check after system updates")
                description: qsTr("Tells you once when an update has broken an add-on.")
                onClicked: page.set("check_after_updates", !checked)
            }
            TextSwitch {
                automaticCheck: false
                enabled: page.known
                checked: page.known && app.report.options.fetch_copies
                text: qsTr("Fetch package copies by itself")
                description: qsTr("From GitHub, only on Wi-Fi and only while the app is open.")
                onClicked: page.set("fetch_copies", !checked)
            }
            Words {
                small: true
                text: page.refused
            }
            Item { width: 1; height: Theme.paddingMedium }
            VersionRow {
                name: qsTr("Saved packages")
                version: qsTr("%1 MB").arg(page.known ? Math.round(app.report.stored / 1048576) : 0)
            }

            SectionHeader {
                visible: page.known && app.report.history.length > 0
                text: qsTr("What was done")
            }
            Repeater {
                model: page.known ? app.report.history : []
                Words {
                    small: true
                    textFormat: Text.PlainText
                    text: Texts.done(modelData)
                }
            }
        }
        VerticalScrollDecorator {}
    }
}
