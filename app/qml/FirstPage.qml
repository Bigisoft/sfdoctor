import QtQuick 2.6
import Sailfish.Silica 1.0
import "Texts.js" as Texts

Page {
    id: page

    readonly property bool inView: status === PageStatus.Active && Qt.application.active
    onInViewChanged: if (inView) app.checkWhenOld()

    SilicaListView {
        id: list
        anchors.fill: parent
        model: app.report && !app.helperSilent ? app.report.addons : []

        PullDownMenu {
            busy: app.checking
            MenuItem {
                text: qsTr("Settings")
                onClicked: pageStack.push(Qt.resolvedUrl("SettingsPage.qml"))
            }
            MenuItem {
                text: qsTr("Check again")
                onClicked: app.check()
            }
        }

        header: Column {
            width: list.width
            PageHeader { title: qsTr("Add-on doctor") }
            Label {
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                wrapMode: Text.Wrap
                font.pixelSize: Theme.fontSizeExtraLarge
                color: Theme.highlightColor
                textFormat: Text.PlainText
                text: app.helperSilent ? Texts.couldNotCheck() : Texts.sentence(app.checking ? null : app.report)
            }
            Label {
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                wrapMode: Text.Wrap
                font.pixelSize: Theme.fontSizeSmall
                color: Theme.secondaryHighlightColor
                textFormat: Text.PlainText
                text: app.helperSilent ? Texts.silence(app.silence)
                    : app.report && !app.checking ? Texts.checkedLine(app.report, app.nowSeconds) : " "
            }
            Label {
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                visible: text !== ""
                topPadding: Theme.paddingMedium
                wrapMode: Text.Wrap
                font.pixelSize: Theme.fontSizeSmall
                color: Theme.highlightColor
                textFormat: Text.PlainText
                text: app.report && !app.helperSilent ? Texts.doctorLine(app.report.doctor) : ""
            }
            Item { width: 1; height: Theme.paddingLarge }
        }

        delegate: ListItem {
            id: row
            contentHeight: Math.max(Theme.itemSizeSmall, words.height + 2 * Theme.paddingMedium)
            onClicked: app.openAddon(modelData.id)

            StateGlyph {
                id: glyph
                x: Theme.horizontalPageMargin
                anchors.verticalCenter: parent.verticalCenter
                kind: modelData.state
            }
            Column {
                id: words
                anchors {
                    left: glyph.right
                    leftMargin: Theme.paddingLarge
                    right: parent.right
                    rightMargin: Theme.horizontalPageMargin
                    verticalCenter: parent.verticalCenter
                }
                Label {
                    width: parent.width
                    truncationMode: TruncationMode.Fade
                    color: row.highlighted ? Theme.highlightColor : Theme.primaryColor
                    textFormat: Text.PlainText
                    text: modelData.name
                }
                Label {
                    width: parent.width
                    height: text === "" ? 0 : implicitHeight
                    truncationMode: TruncationMode.Fade
                    font.pixelSize: Theme.fontSizeExtraSmall
                    color: row.highlighted ? Theme.secondaryHighlightColor : Theme.secondaryColor
                    textFormat: Text.PlainText
                    text: Texts.listLine(modelData)
                }
            }
        }
        VerticalScrollDecorator {}
    }
}
