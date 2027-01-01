import QtQuick 2.0
import Sailfish.Silica 1.0

Page {
    id: page
    allowedOrientations: Orientation.All

    property bool busy: false
    property string bannerText: ""

    function callService(action) {
        busy = true
        bannerText = ""
        app.apiRequest("POST", "/service/" + action, {}, function(code, data) {
            busy = false
            if (code !== 200 || !data || !data.ok) {
                bannerText = (data && data.error) ? data.error : ("Failed to " + action + " service")
            }
            app.refreshStatus()
        })
    }

    function formatRss() {
        if (!app.serviceActive || app.daemonRssKb <= 0) return ""
        return " (" + (app.daemonRssKb / 1024.0).toFixed(1) + " MB RAM)"
    }

    function formatState() {
        if (!app.serviceActive) return "Stopped (0 MB RAM)"
        if (app.backupState === "paused" && app.pauseReason) return "Paused — " + app.pauseReason
        if (app.backupState === "unconfigured") return "Not configured"
        if (app.backupState === "uploading") return "Uploading" + (app.currentFile ? (": " + app.currentFile) : "…")
        if (app.backupState === "scanning") return "Scanning folders…"
        if (app.backupState === "error") return "Error"
        return "Idle"
    }

    onStatusChanged: {
        if (status === PageStatus.Active) {
            app.refreshStatus()
            flick.forceActiveFocus()
        }
    }

    SilicaFlickable {
        id: flick
        anchors.fill: parent
        contentHeight: col.height + Theme.paddingLarge
        focus: true

        Keys.onUpPressed: contentY = Math.max(0, contentY - Theme.itemSizeSmall)
        Keys.onDownPressed: contentY = Math.min(Math.max(0, contentHeight - height), contentY + Theme.itemSizeSmall)

        PullDownMenu {
            MenuItem {
                text: "Server & Auth"
                onClicked: pageStack.push(Qt.resolvedUrl("ServerPage.qml"))
            }
            MenuItem {
                text: "Backup Directories"
                onClicked: pageStack.push(Qt.resolvedUrl("DirectoriesPage.qml"))
            }
            MenuItem {
                text: "Sync Now"
                enabled: app.serviceActive && app.configured
                onClicked: app.triggerSync(true)
            }
            MenuItem {
                text: "Refresh Status"
                onClicked: app.refreshStatus()
            }
        }

        Column {
            id: col
            width: parent.width
            spacing: Theme.paddingSmall

            PageHeader {
                title: "Callback Immich"
                description: app.serverVersion ? ("Immich " + app.serverVersion) : "Lightweight photo backup"
            }

            SectionHeader { text: "Background Service" }

            DetailItem {
                label: "Service"
                value: (app.serviceActive ? "Running" : "Stopped") + formatRss()
            }

            DetailItem {
                label: "Status"
                value: formatState()
            }

            Row {
                anchors.horizontalCenter: parent.horizontalCenter
                spacing: Theme.paddingMedium

                Button {
                    text: app.serviceActive ? "Stop Service" : "Start Service"
                    enabled: !page.busy
                    onClicked: callService(app.serviceActive ? "stop" : "start")
                }

                Button {
                    text: "Sync Now"
                    enabled: !page.busy && app.serviceActive && app.configured
                    onClicked: {
                        bannerText = ""
                        app.triggerSync(true, function(code, data) {
                            if (code === 200 && data && data.ok) {
                                bannerText = "Sync triggered"
                            } else {
                                bannerText = (data && data.error) ? data.error : "Failed to trigger sync"
                            }
                        })
                    }
                }
            }

            TextSwitch {
                text: "Start automatically on boot"
                description: "Run lightweight background backup daemon after reboot"
                automaticCheck: false
                checked: app.serviceEnabled
                enabled: !page.busy
                onClicked: callService(app.serviceEnabled ? "disable" : "enable")
            }

            Label {
                visible: bannerText.length > 0
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * Theme.horizontalPageMargin
                text: bannerText
                color: Theme.highlightColor
                font.pixelSize: Theme.fontSizeSmall
                wrapMode: Text.WordWrap
            }

            Label {
                visible: app.lastError.length > 0
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * Theme.horizontalPageMargin
                text: "Last error: " + app.lastError
                color: "#ff6666"
                font.pixelSize: Theme.fontSizeExtraSmall
                wrapMode: Text.WordWrap
            }

            SectionHeader { text: "Backup Summary" }

            DetailItem {
                label: "Backed up"
                value: String(app.backedUpCount)
            }
            DetailItem {
                label: "Pending"
                value: String(app.pendingCount)
            }
            DetailItem {
                label: "Failed"
                value: String(app.failedCount)
            }
            DetailItem {
                label: "Folders"
                value: String(app.directoryCount) + " configured"
            }
            DetailItem {
                label: "Host"
                value: app.serverUrl.length > 0 ? app.serverUrl : "Not set"
            }

            Button {
                visible: app.failedCount > 0
                anchors.horizontalCenter: parent.horizontalCenter
                text: "Retry Failed (" + app.failedCount + ")"
                onClicked: {
                    bannerText = ""
                    app.apiRequest("POST", "/retry-failed", {}, function(code, data) {
                        if (code === 200 && data && data.ok) {
                            bannerText = "Retrying failed uploads"
                        } else {
                            bannerText = (data && data.error) ? data.error : "Failed to retry uploads"
                        }
                        app.refreshStatus()
                    })
                }
            }

            SectionHeader { text: "Configuration" }

            BackgroundItem {
                width: parent.width
                height: Theme.itemSizeSmall
                onClicked: pageStack.push(Qt.resolvedUrl("ServerPage.qml"))
                Label {
                    anchors {
                        left: parent.left
                        right: parent.right
                        leftMargin: Theme.horizontalPageMargin
                        rightMargin: Theme.horizontalPageMargin
                        verticalCenter: parent.verticalCenter
                    }
                    text: "Server & Auth"
                    color: parent.highlighted ? Theme.highlightColor : Theme.primaryColor
                }
            }

            BackgroundItem {
                width: parent.width
                height: Theme.itemSizeSmall
                onClicked: pageStack.push(Qt.resolvedUrl("DirectoriesPage.qml"))
                Label {
                    anchors {
                        left: parent.left
                        right: parent.right
                        leftMargin: Theme.horizontalPageMargin
                        rightMargin: Theme.horizontalPageMargin
                        verticalCenter: parent.verticalCenter
                    }
                    text: "Backup Directories (" + app.directoryCount + ")"
                    color: parent.highlighted ? Theme.highlightColor : Theme.primaryColor
                }
            }
        }
    }
}
