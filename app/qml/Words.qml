import QtQuick 2.6
import Sailfish.Silica 1.0

// A paragraph on an add-on's page. Without words it takes no room.
Label {
    property bool small: false

    x: Theme.horizontalPageMargin
    width: parent ? parent.width - 2 * x : 0
    visible: text !== ""
    wrapMode: Text.Wrap
    textFormat: Text.PlainText
    font.pixelSize: small ? Theme.fontSizeExtraSmall : Theme.fontSizeMedium
    color: small ? Theme.secondaryHighlightColor : Theme.highlightColor
}
