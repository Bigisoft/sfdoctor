import QtQuick 2.6
import Sailfish.Silica 1.0

Item {
    property alias name: left.text
    property alias version: right.text

    width: parent ? parent.width : 0
    height: left.height

    Label {
        id: left
        x: Theme.horizontalPageMargin
        textFormat: Text.PlainText
    }
    Label {
        id: right
        anchors {
            left: left.right
            leftMargin: Theme.paddingLarge
            right: parent.right
            rightMargin: Theme.horizontalPageMargin
        }
        horizontalAlignment: Text.AlignRight
        truncationMode: TruncationMode.Fade
        color: Theme.highlightColor
        textFormat: Text.PlainText
    }
}
