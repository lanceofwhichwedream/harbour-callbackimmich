import QtQuick 2.0
import Sailfish.Silica 1.0

Page {
    id: page
    allowedOrientations: Orientation.All

    property bool loading: true
    property bool saving: false
    property bool testing: false
    property bool apiKeySet: false
    property string apiKeyMasked: ""
    property string feedbackText: ""
    property bool feedbackError: false

    function loadConfig() {
        loading = true
        app.apiRequest("GET", "/config", null, function(code, data) {
            loading = false
            if (code !== 200 || !data || !data.ok) return
            urlField.text = data.server_url || ""
            apiKeySet = !!data.api_key_set
            apiKeyMasked = data.api_key_masked || ""
            keyField.text = ""
            insecureSwitch.checked = !!data.insecure_skip_verify
            wifiSwitch.checked = data.wifi_only !== undefined ? !!data.wifi_only : true
            chargingSwitch.checked = !!data.charging_only
            minBattSlider.value = data.min_battery !== undefined ? data.min_battery : 20
            intervalSlider.value = data.scan_interval_minutes !== undefined ? data.scan_interval_minutes : 30
        })
    }

    function saveConfig() {
        saving = true
        feedbackText = ""
        var payload = {
            server_url: urlField.text.trim(),
            insecure_skip_verify: insecureSwitch.checked,
            wifi_only: wifiSwitch.checked,
            charging_only: chargingSwitch.checked,
            min_battery: Math.round(minBattSlider.value),
            scan_interval_minutes: Math.round(intervalSlider.value)
        }
        if (keyField.text.trim().length > 0) {
            payload.api_key = keyField.text.trim()
        }
        app.apiRequest("POST", "/config", payload, function(code, data) {
            saving = false
            if (code === 200 && data && data.ok) {
                feedbackError = false
                feedbackText = "Saved."
                loadConfig()
                app.refreshStatus()
            } else {
                feedbackError = true
                feedbackText = (data && data.error) ? data.error : "Save failed"
            }
        })
    }

    function testConnection() {
        testing = true
        feedbackError = false
        feedbackText = "Testing connection…"
        var payload = {
            server_url: urlField.text.trim(),
            api_key: keyField.text.trim(),
            insecure_skip_verify: insecureSwitch.checked
        }
        app.apiRequest("POST", "/test-connection", payload, function(code, data) {
            testing = false
            if (code === 200 && data && data.ok) {
                feedbackError = false
                var who = data.user_email || data.user_name || "authenticated"
                feedbackText = "Connected! Immich " + (data.server_version || "") + " (" + who + ")"
            } else {
                feedbackError = true
                feedbackText = (data && data.error) ? data.error : "Connection failed"
            }
        })
    }

    Component.onCompleted: loadConfig()

    SilicaFlickable {
        anchors.fill: parent
        contentHeight: col.height + Theme.paddingLarge

        Column {
            id: col
            width: parent.width
            spacing: Theme.paddingSmall

            PageHeader {
                title: "Server & Auth"
            }

            TextField {
                id: urlField
                width: parent.width
                label: "Immich Server URL"
                placeholderText: "https://immich.example.com"
                inputMethodHints: Qt.ImhUrlCharactersOnly | Qt.ImhNoAutoUppercase
                EnterKey.iconSource: "image://theme/icon-m-enter-next"
                EnterKey.onClicked: keyField.focus = true
            }

            TextField {
                id: keyField
                width: parent.width
                label: apiKeySet ? ("API Key (saved: " + apiKeyMasked + ")") : "API Key"
                placeholderText: apiKeySet ? "Leave blank to keep saved key" : "Paste Immich API key"
                echoMode: showKeySwitch.checked ? TextInput.Normal : TextInput.Password
                inputMethodHints: Qt.ImhNoAutoUppercase | Qt.ImhNoPredictiveText
            }

            Button {
                anchors.horizontalCenter: parent.horizontalCenter
                text: "Paste API Key"
                onClicked: {
                    var clip = Clipboard.text ? Clipboard.text.trim() : ""
                    if (clip.length > 0) {
                        keyField.text = clip
                        feedbackError = false
                        feedbackText = "Pasted API key from clipboard (" + clip.length + " chars)."
                    } else {
                        keyField.forceActiveFocus()
                        keyField.paste()
                        if (keyField.text.trim().length > 0) {
                            keyField.text = keyField.text.trim()
                            feedbackError = false
                            feedbackText = "Pasted API key from clipboard."
                        } else {
                            feedbackError = true
                            feedbackText = "Clipboard is empty."
                        }
                    }
                }
            }

            TextSwitch {
                id: showKeySwitch
                text: "Show API key"
                checked: false
            }

            TextSwitch {
                id: insecureSwitch
                text: "Allow self-signed TLS certificate"
                checked: false
            }

            Row {
                anchors.horizontalCenter: parent.horizontalCenter
                spacing: Theme.paddingMedium

                Button {
                    text: testing ? "Testing…" : "Test"
                    enabled: !loading && !testing && !saving
                    onClicked: testConnection()
                }

                Button {
                    text: saving ? "Saving…" : "Save"
                    enabled: !loading && !saving && !testing
                    onClicked: saveConfig()
                }
            }

            Label {
                visible: feedbackText.length > 0
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * Theme.horizontalPageMargin
                text: feedbackText
                color: feedbackError ? "#ff6666" : Theme.highlightColor
                font.pixelSize: Theme.fontSizeSmall
                wrapMode: Text.WordWrap
            }

            SectionHeader { text: "Backup Conditions" }

            TextSwitch {
                id: wifiSwitch
                text: "Wi-Fi only"
                description: "Pause uploads when not on Wi-Fi"
                checked: true
            }

            TextSwitch {
                id: chargingSwitch
                text: "Charging only"
                description: "Only upload while plugged in"
                checked: false
            }

            Slider {
                id: minBattSlider
                width: parent.width
                label: "Minimum battery"
                minimumValue: 0
                maximumValue: 80
                stepSize: 5
                value: 20
                valueText: Math.round(value) + "%"
            }

            Slider {
                id: intervalSlider
                width: parent.width
                label: "Periodic scan interval"
                minimumValue: 5
                maximumValue: 180
                stepSize: 5
                value: 30
                valueText: Math.round(value) + " min"
            }
        }
    }
}
