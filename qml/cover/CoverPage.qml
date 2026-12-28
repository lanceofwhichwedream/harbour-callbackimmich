import QtQuick 2.0
import Sailfish.Silica 1.0

CoverBackground {
    Column {
        anchors {
            left: parent.left
            right: parent.right
            top: parent.top
            margins: Theme.paddingMedium
        }
        spacing: Theme.paddingSmall

        Label {
            width: parent.width
            text: "Callback Immich"
            font.pixelSize: Theme.fontSizeMedium
            color: Theme.highlightColor
            truncationMode: TruncationMode.Fade
        }

        Label {
            width: parent.width
            text: app.serviceActive ? ("Running (" + app.backupState + ")") : "Service stopped"
            font.pixelSize: Theme.fontSizeSmall
            color: app.serviceActive ? Theme.primaryColor : Theme.secondaryColor
            wrapMode: Text.WordWrap
        }

        Label {
            width: parent.width
            text: "Backed up: " + app.backedUpCount
            font.pixelSize: Theme.fontSizeExtraSmall
            color: Theme.secondaryColor
        }

        Label {
            width: parent.width
            visible: app.daemonRssKb > 0
            text: "RAM: " + (app.daemonRssKb / 1024.0).toFixed(1) + " MB"
            font.pixelSize: Theme.fontSizeExtraSmall
            color: Theme.secondaryHighlightColor
        }
    }

    CoverActionList {
        CoverAction {
            iconSource: "image://theme/icon-cover-sync"
            onTriggered: app.triggerSync(false)
        }
    }
}
