import QtQuick 2.6
import Sailfish.Silica 1.0

// The sign in front of an add-on: a check mark, an exclamation mark, a dot for
// a step that is left, or an empty ring for switched off.
Canvas {
    id: glyph

    property string kind: "fine"
    property color mark: kind === "fine" ? "#8fd6a3" : kind === "off" ? Theme.secondaryColor
                       : kind === "step" ? Theme.highlightColor : "#ff9a76"

    implicitWidth: Theme.iconSizeExtraSmall
    implicitHeight: Theme.iconSizeExtraSmall

    onKindChanged: requestPaint()
    onMarkChanged: requestPaint()

    onPaint: {
        var c = getContext("2d"), s = Math.min(width, height)
        c.reset()
        c.strokeStyle = glyph.mark
        c.fillStyle = glyph.mark
        c.lineWidth = s / 10
        c.lineCap = "round"
        c.lineJoin = "round"
        c.beginPath()
        if (glyph.kind === "fine") {
            c.moveTo(s * 0.15, s * 0.55)
            c.lineTo(s * 0.4, s * 0.8)
            c.lineTo(s * 0.88, s * 0.22)
            c.stroke()
        } else if (glyph.kind === "off") {
            c.arc(s / 2, s / 2, s * 0.38, 0, 2 * Math.PI)
            c.stroke()
        } else if (glyph.kind === "step") {
            c.arc(s / 2, s / 2, s * 0.38, 0, 2 * Math.PI)
            c.stroke()
            c.beginPath()
            c.arc(s / 2, s / 2, s * 0.15, 0, 2 * Math.PI)
            c.fill()
        } else {
            c.arc(s / 2, s / 2, s * 0.45, 0, 2 * Math.PI)
            c.fill()
            c.strokeStyle = "#1b1b1b"
            c.beginPath()
            c.moveTo(s / 2, s * 0.27)
            c.lineTo(s / 2, s * 0.53)
            c.moveTo(s / 2, s * 0.73)
            c.lineTo(s / 2, s * 0.735)
            c.stroke()
        }
    }
}
