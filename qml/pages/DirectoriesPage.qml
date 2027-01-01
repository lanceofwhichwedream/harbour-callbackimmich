import QtQuick 2.0
import Sailfish.Silica 1.0

Page {
    id: page
    allowedOrientations: Orientation.All

    property bool saving: false
    property string feedbackText: ""

    ListModel {
        id: dirModel
    }

    function loadDirs() {
        app.apiRequest("GET", "/directories", null, function(code, data) {
            if (code !== 200 || !data || !data.ok || !data.directories) return
            dirModel.clear()
            for (var i = 0; i < data.directories.length; i++) {
                dirModel.append(data.directories[i])
            }
        })
    }

    function saveDirs() {
        saving = true
        feedbackText = ""
        var selected = []
        for (var i = 0; i < dirModel.count; i++) {
            var item = dirModel.get(i)
            if (item.selected) {
                selected.push(item.path)
            }
        }
        app.apiRequest("POST", "/config", { directories: selected }, function(code, data) {
            saving = false
            if (code === 200 && data && data.ok) {
                feedbackText = "Saved " + selected.length + " folder(s)."
                loadDirs()
                app.refreshStatus()
            } else {
                feedbackText = (data && data.error) ? data.error : "Save failed"
            }
        })
    }

    function addCustomDir() {
        var p = customField.text.trim()
        if (p.length === 0) return
        for (var i = 0; i < dirModel.count; i++) {
            if (dirModel.get(i).path === p) {
                dirModel.setProperty(i, "selected", true)
                customField.text = ""
                return
            }
        }
        dirModel.append({
            label: "Custom",
            path: p,
            exists: true,
            selected: true
        })
        customField.text = ""
    }

    Component.onCompleted: loadDirs()

    SilicaFlickable {
        anchors.fill: parent
        contentHeight: col.height + Theme.paddingLarge

        Column {
            id: col
            width: parent.width
            spacing: Theme.paddingSmall

            PageHeader {
                title: "Backup Directories"
            }

            Repeater {
                model: dirModel
                delegate: TextSwitch {
                    text: model.label
                    description: model.path + (model.exists ? "" : " (not created yet)")
                    automaticCheck: false
                    checked: model.selected
                    onClicked: dirModel.setProperty(index, "selected", !model.selected)
                }
            }

            SectionHeader { text: "Add Custom Directory" }

            TextField {
                id: customField
                width: parent.width
                label: "Directory path"
                placeholderText: "/home/defaultuser/Pictures/MyAlbum"
                inputMethodHints: Qt.ImhNoAutoUppercase | Qt.ImhNoPredictiveText
                EnterKey.onClicked: addCustomDir()
            }

            Row {
                anchors.horizontalCenter: parent.horizontalCenter
                spacing: Theme.paddingMedium

                Button {
                    text: "Add"
                    enabled: customField.text.trim().length > 0
                    onClicked: addCustomDir()
                }

                Button {
                    text: saving ? "Saving…" : "Save Folders"
                    enabled: !saving
                    onClicked: saveDirs()
                }
            }

            Label {
                visible: feedbackText.length > 0
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * Theme.horizontalPageMargin
                text: feedbackText
                color: Theme.highlightColor
                font.pixelSize: Theme.fontSizeSmall
                wrapMode: Text.WordWrap
            }
        }
    }
}
