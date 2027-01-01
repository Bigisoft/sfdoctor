import QtQuick 2.6
import Sailfish.Silica 1.0
import "Texts.js" as Texts

CoverBackground {
    Column {
        x: Theme.paddingLarge
        width: parent.width - 2 * x
        anchors.verticalCenter: parent.verticalCenter
        spacing: Theme.paddingMedium

        Label {
            width: parent.width
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.Wrap
            color: Theme.highlightColor
            text: qsTr("Add-on doctor")
        }
        Label {
            width: parent.width
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.Wrap
            font.pixelSize: Theme.fontSizeSmall
            textFormat: Text.PlainText
            text: app.helperSilent ? Texts.couldNotCheck() : Texts.sentence(app.report)
        }
    }
}
