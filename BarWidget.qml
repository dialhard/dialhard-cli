import QtQuick
import QtQuick.Layouts
import Quickshell
import qs.Commons
import qs.Commons as Commons
import qs.Ui

BarWidget {
    id: root

    moduleName: "io.github.r0busta.dialhard"

    readonly property bool opened: panelLoader.item ? panelLoader.item.opened === true : false
    readonly property bool popoutSwitchClosing: panelLoader.item ? panelLoader.item.popoutSwitchClosing === true : false
    readonly property bool activeCall: panelLoader.item ? panelLoader.item.hasActiveCall === true : false

    function open() {
        if (panelLoader.item && typeof panelLoader.item.open === "function") {
            panelLoader.item.open();
        }
    }

    function close() {
        if (panelLoader.item && typeof panelLoader.item.close === "function") {
            panelLoader.item.close();
        }
    }

    function toggle() {
        if (panelLoader.item && typeof panelLoader.item.toggle === "function") {
            panelLoader.item.toggle();
        }
    }

    function closeForPopoutSwitch() {
        if (panelLoader.item && typeof panelLoader.item.closeForPopoutSwitch === "function") {
            panelLoader.item.closeForPopoutSwitch();
        }
    }

    function injectPanel() {
        var target = panelLoader.item;
        if (!target) return;
        if ("bar" in target) target.bar = root.bar;
        if ("settings" in target) target.settings = root.settings;
        if ("anchorItem" in target) target.anchorItem = button;
        if ("hostWidget" in target) target.hostWidget = root;
    }

    implicitWidth: button.implicitWidth
    implicitHeight: button.implicitHeight

    onBarChanged: injectPanel()
    onSettingsChanged: injectPanel()

    Item {
        id: button
        implicitWidth: root.vertical
            ? Math.max(Style.space(3), contentBox.implicitWidth + Style.space(1))
            : contentBox.implicitWidth + Style.space(2)
        implicitHeight: root.vertical
            ? contentBox.implicitHeight + Style.space(2)
            : Math.max(Style.space(3), contentBox.implicitHeight + Style.space(1))

        Rectangle {
            anchors.fill: parent
            radius: Style.radius ? Style.radius.sm : 6
            color: root.opened
                ? (Commons.Color.surfaceVariant || "#2a273f")
                : (mouseArea.containsMouse ? Qt.rgba(1, 1, 1, 0.08) : "transparent")
        }

        GridLayout {
            id: contentBox
            anchors.centerIn: parent
            columns: root.vertical ? 1 : 3
            columnSpacing: Style.space(1)
            rowSpacing: Style.space(0.5)

            Text {
                text: "\udb80\udff2"
                textFormat: Text.PlainText
                color: root.activeCall
                    ? (Commons.Color.accent || "#9ccfd8")
                    : root.barForeground
                font.family: Style.font.family
                font.pixelSize: Style.font.pixelSize
                Layout.alignment: Qt.AlignCenter
            }

            Text {
                visible: !root.vertical
                text: root.activeCall ? "In Call" : "Dial"
                textFormat: Text.PlainText
                color: root.activeCall
                    ? (Commons.Color.accent || "#9ccfd8")
                    : root.barForeground
                font.family: Style.font.family
                font.pixelSize: Style.font.pixelSize
                Layout.alignment: Qt.AlignCenter
            }

            Rectangle {
                visible: root.activeCall
                width: 6
                height: 6
                radius: 3
                color: Commons.Color.accent || "#9ccfd8"
                Layout.alignment: Qt.AlignCenter
            }
        }

        MouseArea {
            id: mouseArea
            anchors.fill: parent
            hoverEnabled: true
            cursorShape: Qt.PointingHandCursor
            onClicked: root.toggle()
        }
    }

    Loader {
        id: panelLoader
        active: true
        source: Qt.resolvedUrl("Panel.qml")
        visible: false
        onLoaded: {
            root.injectPanel();
            Qt.callLater(root.injectPanel);
        }
    }
}
