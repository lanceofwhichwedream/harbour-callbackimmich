package sysgate

import (
	"github.com/godbus/dbus/v5"
)

type Status struct {
	WiFiConnected bool `json:"wifi_connected"`
	Charging      bool `json:"charging"`
	BatteryLevel  int  `json:"battery_level"`
	Known         bool `json:"known"`
}

// Query reads Wi-Fi state from ConnMan and charger/battery state from Sailfish MCE
// over the system D-Bus. If D-Bus is unavailable (e.g. unit tests), it returns
// safe defaults with Known=false.
func Query() Status {
	st := Status{
		WiFiConnected: true,
		Charging:      false,
		BatteryLevel:  100,
		Known:         false,
	}
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return st
	}
	defer conn.Close()

	if wifi, ok := queryConnManWiFi(conn); ok {
		st.WiFiConnected = wifi
		st.Known = true
	}
	if charging, ok := queryMCECharger(conn); ok {
		st.Charging = charging
		st.Known = true
	}
	if level, ok := queryMCEBattery(conn); ok {
		st.BatteryLevel = level
		st.Known = true
	}
	return st
}

func queryConnManWiFi(conn *dbus.Conn) (bool, bool) {
	type serviceEntry struct {
		Path  dbus.ObjectPath
		Props map[string]dbus.Variant
	}
	var services []serviceEntry
	obj := conn.Object("net.connman", dbus.ObjectPath("/"))
	if err := obj.Call("net.connman.Manager.GetServices", 0).Store(&services); err != nil {
		return false, false
	}
	for _, svc := range services {
		t, _ := svc.Props["Type"].Value().(string)
		s, _ := svc.Props["State"].Value().(string)
		if t == "wifi" && (s == "online" || s == "ready") {
			return true, true
		}
	}
	return false, true
}

func queryMCECharger(conn *dbus.Conn) (bool, bool) {
	var state string
	obj := conn.Object("com.nokia.mce", dbus.ObjectPath("/com/nokia/mce/request"))
	if err := obj.Call("com.nokia.mce.request.get_charger_state", 0).Store(&state); err != nil {
		return false, false
	}
	return state == "on", true
}

func queryMCEBattery(conn *dbus.Conn) (int, bool) {
	var level int32
	obj := conn.Object("com.nokia.mce", dbus.ObjectPath("/com/nokia/mce/request"))
	if err := obj.Call("com.nokia.mce.request.get_battery_level", 0).Store(&level); err != nil {
		return 0, false
	}
	return int(level), true
}
