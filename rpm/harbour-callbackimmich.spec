Name:           harbour-callbackimmich
Version:        1.0.2
Release:        1
Summary:        Lightweight native Immich photo backup daemon and Sailfish OS UI
License:        MIT
URL:            https://github.com/lanceofwhichwedream/harbour-callbackimmich
Source0:        %{name}-%{version}.tar.gz
BuildRequires:  golang >= 1.21
Requires:       libsailfishapp

%define _build_id_links none
%global debug_package %{nil}

%description
Callback Immich is a memory-efficient pure-Go background photo/video backup
daemon for Immich (supporting both Immich v2 and v3 via SHA-1 deduplication
and streaming multipart uploads) with a focused Sailfish Silica UI for
configuring host/API-key auth, backup directories, and starting/stopping the
background service.

%if "%{?vendor}" == "chum"
Title: Callback Immich
Type: desktop-application
Categories:
 - Utility
 - Network
DeveloperName: Lance Zeligman
PackagedBy: lanceofwhichwedream
Custom:
  Repo: https://github.com/lanceofwhichwedream/harbour-callbackimmich
Icon: https://raw.githubusercontent.com/lanceofwhichwedream/harbour-callbackimmich/main/icons/harbour-callbackimmich-128.png
Links:
  Homepage: https://github.com/lanceofwhichwedream/harbour-callbackimmich
  Help: https://github.com/lanceofwhichwedream/harbour-callbackimmich/issues
  Bugtracker: https://github.com/lanceofwhichwedream/harbour-callbackimmich/issues
%endif

%prep
%setup -q -n %{name}-%{version}

%build
mkdir -p build
CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags "-s -w -X main.Version=%{version}" -o build/callback-immich .

%install
install -Dm755 build/callback-immich %{buildroot}/usr/bin/callback-immich

install -Dm644 harbour-callbackimmich.desktop %{buildroot}/usr/share/applications/harbour-callbackimmich.desktop

install -Dm644 qml/harbour-callbackimmich.qml %{buildroot}/usr/share/harbour-callbackimmich/qml/harbour-callbackimmich.qml
install -Dm644 qml/cover/CoverPage.qml %{buildroot}/usr/share/harbour-callbackimmich/qml/cover/CoverPage.qml
install -Dm644 qml/pages/MainPage.qml %{buildroot}/usr/share/harbour-callbackimmich/qml/pages/MainPage.qml
install -Dm644 qml/pages/ServerPage.qml %{buildroot}/usr/share/harbour-callbackimmich/qml/pages/ServerPage.qml
install -Dm644 qml/pages/DirectoriesPage.qml %{buildroot}/usr/share/harbour-callbackimmich/qml/pages/DirectoriesPage.qml

install -Dm644 icons/harbour-callbackimmich-86.png %{buildroot}/usr/share/icons/hicolor/86x86/apps/harbour-callbackimmich.png
install -Dm644 icons/harbour-callbackimmich-108.png %{buildroot}/usr/share/icons/hicolor/108x108/apps/harbour-callbackimmich.png
install -Dm644 icons/harbour-callbackimmich-128.png %{buildroot}/usr/share/icons/hicolor/128x128/apps/harbour-callbackimmich.png

install -Dm644 systemd/harbour-callbackimmich.service %{buildroot}/usr/lib/systemd/user/harbour-callbackimmich.service
install -Dm644 systemd/harbour-callbackimmich-ctl.socket %{buildroot}/usr/lib/systemd/user/harbour-callbackimmich-ctl.socket
install -Dm644 systemd/harbour-callbackimmich-ctl.service %{buildroot}/usr/lib/systemd/user/harbour-callbackimmich-ctl.service
mkdir -p %{buildroot}/usr/lib/systemd/user/sockets.target.wants
ln -sf ../harbour-callbackimmich-ctl.socket %{buildroot}/usr/lib/systemd/user/sockets.target.wants/harbour-callbackimmich-ctl.socket

%posttrans
if id defaultuser >/dev/null 2>&1; then
    UID_NUM=$(id -u defaultuser)
    BUS=""
    if [ -S "/run/user/${UID_NUM}/dbus/user_bus_socket" ]; then
        BUS="unix:path=/run/user/${UID_NUM}/dbus/user_bus_socket"
    elif [ -S "/run/user/${UID_NUM}/bus" ]; then
        BUS="unix:path=/run/user/${UID_NUM}/bus"
    fi
    if [ -n "$BUS" ] || [ -d "/run/user/${UID_NUM}/systemd" ]; then
        su - defaultuser -c "XDG_RUNTIME_DIR=/run/user/${UID_NUM} DBUS_SESSION_BUS_ADDRESS=${BUS} systemctl --user daemon-reload && XDG_RUNTIME_DIR=/run/user/${UID_NUM} DBUS_SESSION_BUS_ADDRESS=${BUS} systemctl --user restart harbour-callbackimmich-ctl.socket" >/dev/null 2>&1 || :
    fi
fi

%preun
if [ "$1" = "0" ] && id defaultuser >/dev/null 2>&1; then
    UID_NUM=$(id -u defaultuser)
    BUS=""
    if [ -S "/run/user/${UID_NUM}/dbus/user_bus_socket" ]; then
        BUS="unix:path=/run/user/${UID_NUM}/dbus/user_bus_socket"
    elif [ -S "/run/user/${UID_NUM}/bus" ]; then
        BUS="unix:path=/run/user/${UID_NUM}/bus"
    fi
    if [ -n "$BUS" ] || [ -d "/run/user/${UID_NUM}/systemd" ]; then
        su - defaultuser -c "XDG_RUNTIME_DIR=/run/user/${UID_NUM} DBUS_SESSION_BUS_ADDRESS=${BUS} systemctl --user stop harbour-callbackimmich.service harbour-callbackimmich-ctl.service harbour-callbackimmich-ctl.socket" >/dev/null 2>&1 || :
    fi
fi

%files
/usr/bin/callback-immich
/usr/share/applications/harbour-callbackimmich.desktop
/usr/share/harbour-callbackimmich/qml/harbour-callbackimmich.qml
/usr/share/harbour-callbackimmich/qml/cover/CoverPage.qml
/usr/share/harbour-callbackimmich/qml/pages/MainPage.qml
/usr/share/harbour-callbackimmich/qml/pages/ServerPage.qml
/usr/share/harbour-callbackimmich/qml/pages/DirectoriesPage.qml
/usr/share/icons/hicolor/86x86/apps/harbour-callbackimmich.png
/usr/share/icons/hicolor/108x108/apps/harbour-callbackimmich.png
/usr/share/icons/hicolor/128x128/apps/harbour-callbackimmich.png
/usr/lib/systemd/user/harbour-callbackimmich.service
/usr/lib/systemd/user/harbour-callbackimmich-ctl.socket
/usr/lib/systemd/user/harbour-callbackimmich-ctl.service
/usr/lib/systemd/user/sockets.target.wants/harbour-callbackimmich-ctl.socket
