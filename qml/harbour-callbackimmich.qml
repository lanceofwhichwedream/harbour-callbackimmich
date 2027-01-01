import QtQuick 2.0
import Sailfish.Silica 1.0
import "pages"
import "cover"

ApplicationWindow {
    id: app

    property string apiBase: "http://127.0.0.1:18084"
    property bool serviceActive: false
    property bool serviceEnabled: false
    property int daemonRssKb: 0
    property bool configured: false
    property string serverUrl: ""
    property int directoryCount: 0

    property string backupState: "stopped"
    property string pauseReason: ""
    property string serverVersion: ""
    property int backedUpCount: 0
    property int pendingCount: 0
    property int failedCount: 0
    property string currentFile: ""
    property string lastSyncAt: ""
    property string lastError: ""
    property bool wifiConnected: false
    property bool charging: false
    property int batteryLevel: 100
    property bool statusInFlight: false

    initialPage: Component { MainPage {} }
    cover: Component { CoverPage {} }

    function apiRequest(method, path, payload, callback) {
        var xhr = new XMLHttpRequest()
        xhr.open(method, apiBase + path)
        xhr.setRequestHeader("Content-Type", "application/json")
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE) return
            var parsed = null
            try {
                if (xhr.responseText && xhr.responseText.length > 0) {
                    parsed = JSON.parse(xhr.responseText)
                }
            } catch (e) {}
            if (callback) callback(xhr.status, parsed)
        }
        xhr.send(payload ? JSON.stringify(payload) : null)
    }

    function refreshStatus() {
        if (statusInFlight) return
        statusInFlight = true
        apiRequest("GET", "/status", null, function(code, data) {
            statusInFlight = false
            if (code !== 200 || !data) return
            serviceActive = !!data.service_active
            serviceEnabled = !!data.service_enabled
            daemonRssKb = data.daemon_rss_kb || 0
            configured = !!data.configured
            serverUrl = data.server_url || ""
            directoryCount = data.directory_count || 0
            if (data.backup) {
                backupState = data.backup.state || (serviceActive ? "idle" : "stopped")
                pauseReason = data.backup.pause_reason || ""
                serverVersion = data.backup.server_version || ""
                backedUpCount = data.backup.backed_up || 0
                pendingCount = data.backup.pending || 0
                failedCount = data.backup.failed || 0
                currentFile = data.backup.current_file || ""
                lastSyncAt = data.backup.last_sync_at || ""
                lastError = data.backup.last_error || ""
                wifiConnected = !!data.backup.wifi_connected
                charging = !!data.backup.charging
                batteryLevel = data.backup.battery_level !== undefined ? data.backup.battery_level : 100
            }
        })
    }

    function triggerSync(force, callback) {
        var q = force ? "?force=1" : ""
        apiRequest("POST", "/sync" + q, {}, function(code, data) {
            if (callback) callback(code, data)
            refreshStatus()
        })
    }

    Timer {
        interval: 3000
        running: Qt.application.active
        repeat: true
        onTriggered: app.refreshStatus()
    }

    Component.onCompleted: refreshStatus()
}
