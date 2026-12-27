import QtQuick
import QtQuick.Layouts
import Quickshell
import Quickshell.Io
import qs.Commons
import qs.Commons as Commons
import qs.Ui
import "Model.js" as Model

Panel {
    id: root

    moduleName: "io.github.dialhard.dialer"

    property var anchorItem: null
    property var hostWidget: null
    property bool openedFromHotkey: false

    // Composer state
    property string rawInput: ""
    property string normalizedNumber: ""
    property string dialMode: "browser" // "browser" | "callback"
    property bool cliAvailable: true
    property bool authChecked: false
    property bool authenticated: false
    property bool canCallback: false
    property var forwardTargets: []
    property int selectedTargetIndex: 0

    // Live lookup & call state
    property var lastRate: null
    property string rateSummary: ""
    property bool rateLoading: false
    property var contactMatches: []
    property string statusMessage: ""
    property bool statusError: false
    property bool actionBusy: false
    property var activeSession: null
    readonly property bool hasActiveCall: activeSession !== null

    function open() {
        openedFromHotkey = false;
        if (root.controller && typeof root.controller.show === "function") {
            root.controller.show();
        }
        refreshEnvironment();
        focusTimer.restart();
    }

    function openFromHotkey() {
        openedFromHotkey = true;
        if (root.controller && typeof root.controller.show === "function") {
            root.controller.show();
        }
        refreshEnvironment();
        focusTimer.restart();
    }

    function close() {
        if (root.controller && typeof root.controller.hide === "function") {
            root.controller.hide();
        }
    }

    function toggle() {
        if (root.opened) {
            close();
        } else {
            open();
        }
    }

    function closeForPopoutSwitch() {
        close();
    }

    function refreshEnvironment() {
        if (!authStatusProc.running) {
            authStatusProc.command = ["dialhard", "auth", "status", "--json"];
            authStatusProc.running = true;
        }
    }

    function loadForwardTargets() {
        if (!authenticated || targetsProc.running) return;
        targetsProc.command = ["dialhard", "routing", "targets", "--json"];
        targetsProc.running = true;
    }

    function handleInputEdited(text) {
        rawInput = text;
        statusMessage = "";
        statusError = false;

        if (Model.isContactQuery(text)) {
            normalizedNumber = "";
            rateSummary = "";
            lastRate = null;
            if (authenticated) {
                contactDebounce.restart();
            }
            return;
        }

        contactMatches = [];
        normalizedNumber = Model.normalizeDialInput(text);
        if (Model.isValidE164(normalizedNumber)) {
            rateDebounce.restart();
        } else {
            rateDebounce.stop();
            rateSummary = "";
            lastRate = null;
        }
    }

    function appendDialKey(key) {
        if (hasActiveCall && Model.isValidDtmf(key)) {
            sendDtmf(key);
            return;
        }
        var current = Model.normalizeDialInput(rawInput);
        if (key === "+" && current.indexOf("+") === 0) {
            return;
        }
        if (key === "+" && current.length === 0) {
            setDialNumber("+");
            return;
        }
        if (key === "+") {
            setDialNumber("+" + current);
            return;
        }
        var next = current + key;
        if (next.length > 16) return;
        setDialNumber(next);
    }

    function backspaceDialKey() {
        if (rawInput.length === 0) return;
        setDialNumber(rawInput.slice(0, rawInput.length - 1));
    }

    function clearComposer() {
        setDialNumber("");
        contactMatches = [];
        statusMessage = "";
        statusError = false;
    }

    function setDialNumber(value) {
        rawInput = value;
        numberInput.text = value;
        handleInputEdited(value);
    }

    function triggerPrimaryDial() {
        if (actionBusy || !cliAvailable) return;
        var num = Model.normalizeDialInput(rawInput);
        if (!Model.isValidE164(num)) {
            statusError = true;
            statusMessage = "Enter a valid E.164 number (e.g. +81312345678).";
            return;
        }

        if (dialMode === "callback") {
            if (!authenticated || forwardTargets.length === 0) {
                statusError = true;
                statusMessage = "Add a verified forwarding number and sign in to use Callback mode.";
                return;
            }
            var target = forwardTargets[selectedTargetIndex] || forwardTargets[0];
            var cbArgs = Model.buildCallbackDialArgs(num, target.id);
            if (!cbArgs) return;
            actionBusy = true;
            statusError = false;
            statusMessage = "Ringing " + target.label + "\u2026";
            dialProc.command = cbArgs;
            dialProc.running = true;
            return;
        }

        var browserArgs = Model.buildBrowserDialArgs(num);
        if (!browserArgs) return;
        actionBusy = true;
        statusError = false;
        statusMessage = "Opening Dialhard dialer\u2026";
        dialProc.command = browserArgs;
        dialProc.running = true;
    }

    function sendDtmf(digit) {
        if (!activeSession || dtmfProc.running) return;
        var args = Model.buildDtmfArgs(activeSession.sessionId, digit);
        if (!args) return;
        dtmfProc.command = args;
        dtmfProc.running = true;
    }

    function bridgeDestination() {
        if (!activeSession || !activeSession.needsBridge || bridgeProc.running) return;
        var args = Model.buildBridgeDestinationArgs(activeSession.sessionId, activeSession.toNumber);
        if (!args) return;
        actionBusy = true;
        statusError = false;
        statusMessage = "Dialing " + activeSession.toNumber + "\u2026";
        bridgeProc.command = args;
        bridgeProc.running = true;
    }

    function endActiveSession() {
        if (!activeSession || endProc.running) return;
        var args = Model.buildEndSessionArgs(activeSession.sessionId);
        if (!args) return;
        actionBusy = true;
        endProc.command = args;
        endProc.running = true;
    }

    Timer {
        id: focusTimer
        interval: 60
        repeat: false
        onTriggered: numberInput.forceActiveFocus()
    }

    Timer {
        id: rateDebounce
        interval: 280
        repeat: false
        onTriggered: {
            if (!cliAvailable || rateProc.running) return;
            var args = Model.buildRateArgs(root.normalizedNumber);
            if (!args) return;
            root.rateLoading = true;
            rateProc.command = args;
            rateProc.running = true;
        }
    }

    Timer {
        id: contactDebounce
        interval: 240
        repeat: false
        onTriggered: {
            if (!cliAvailable || !root.authenticated || contactProc.running) return;
            var args = Model.buildContactSearchArgs(root.rawInput);
            if (!args) return;
            contactProc.command = args;
            contactProc.running = true;
        }
    }

    // Subprocesses: explicit argv arrays only, zero shell interpolation.
    Process {
        id: authStatusProc
        stdout: StdioCollector { id: authStatusOut }
        stderr: StdioCollector { id: authStatusErr }
        onExited: function (code) {
            root.authChecked = true;
            if (code === 127) {
                root.cliAvailable = false;
                root.authenticated = false;
                root.canCallback = false;
                return;
            }
            root.cliAvailable = true;
            if (code === 0) {
                var parsed = Model.parseAuthStatus(authStatusOut.text);
                root.authenticated = parsed.authenticated && parsed.verified;
                root.canCallback = root.authenticated && parsed.scopes.indexOf("sessions:write") !== -1;
                if (root.authenticated) {
                    root.loadForwardTargets();
                }
            }
        }
    }

    Process {
        id: targetsProc
        stdout: StdioCollector { id: targetsOut }
        onExited: function (code) {
            if (code === 0) {
                var parsed = Model.parseTargetsPayload(targetsOut.text);
                root.forwardTargets = parsed;
                if (root.selectedTargetIndex >= parsed.length) {
                    root.selectedTargetIndex = 0;
                }
            }
        }
    }

    Process {
        id: rateProc
        stdout: StdioCollector { id: rateOut }
        stderr: StdioCollector { id: rateErr }
        onExited: function (code) {
            root.rateLoading = false;
            if (code === 127) {
                root.cliAvailable = false;
                return;
            }
            if (code === 0) {
                var parsed = Model.parseRatePayload(rateOut.text);
                if (parsed) {
                    root.lastRate = parsed;
                    root.rateSummary = Model.formatRateSummary(parsed);
                }
            } else if (!root.lastRate) {
                root.rateSummary = Model.parseErrorPayload(rateErr.text);
            }
        }
    }

    Process {
        id: contactProc
        stdout: StdioCollector { id: contactOut }
        onExited: function (code) {
            if (code === 0) {
                root.contactMatches = Model.parseContactsPayload(contactOut.text);
            }
        }
    }

    Process {
        id: dialProc
        stdout: StdioCollector { id: dialOut }
        stderr: StdioCollector { id: dialErr }
        onExited: function (code) {
            root.actionBusy = false;
            if (code === 127) {
                root.cliAvailable = false;
                root.statusError = true;
                root.statusMessage = "dialhard CLI not found in PATH.";
                return;
            }
            if (code !== 0) {
                root.statusError = true;
                root.statusMessage = Model.parseErrorPayload(dialErr.text);
                return;
            }
            if (root.dialMode === "callback") {
                var sess = Model.parseSessionPayload(dialOut.text);
                if (sess) {
                    root.activeSession = sess;
                    root.statusError = false;
                    root.statusMessage = sess.needsBridge
                        ? "Answer your phone, then click Bridge to connect " + sess.toNumber + "."
                        : "Session active (" + sess.phase + ").";
                } else {
                    root.statusError = false;
                    root.statusMessage = "Callback call started.";
                }
            } else {
                root.statusError = false;
                root.statusMessage = "Opened prefilled dialer in browser.";
                root.close();
            }
        }
    }

    Process {
        id: bridgeProc
        stderr: StdioCollector { id: bridgeErr }
        onExited: function (code) {
            root.actionBusy = false;
            if (code === 0 && root.activeSession) {
                root.activeSession = {
                    sessionId: root.activeSession.sessionId,
                    phase: "bridged",
                    toNumber: root.activeSession.toNumber,
                    fromNumber: root.activeSession.fromNumber,
                    needsBridge: false
                };
                root.statusError = false;
                root.statusMessage = "Bridging " + root.activeSession.toNumber + ".";
            } else {
                root.statusError = true;
                root.statusMessage = Model.parseErrorPayload(bridgeErr.text);
            }
        }
    }

    Process {
        id: dtmfProc
        stderr: StdioCollector { id: dtmfErr }
        onExited: function (code) {
            if (code === 0) {
                root.statusError = false;
                root.statusMessage = "Sent DTMF tone.";
            } else {
                root.statusError = true;
                root.statusMessage = Model.parseErrorPayload(dtmfErr.text);
            }
        }
    }

    Process {
        id: endProc
        stderr: StdioCollector { id: endErr }
        onExited: function (code) {
            root.actionBusy = false;
            if (code === 0) {
                root.activeSession = null;
                root.statusError = false;
                root.statusMessage = "Call ended.";
            } else {
                root.statusError = true;
                root.statusMessage = Model.parseErrorPayload(endErr.text);
            }
        }
    }

    // Popover UI Container
    Rectangle {
        id: composerCard
        implicitWidth: 320
        implicitHeight: layout.implicitHeight + Style.space(4)
        radius: Style.radius ? Style.radius.md : 12
        color: Commons.Color.background || "#191724"
        border.width: 1
        border.color: Commons.Color.outline || "#403d52"

        Keys.onEscapePressed: root.close()

        ColumnLayout {
            id: layout
            anchors.fill: parent
            anchors.margins: Style.space(2)
            spacing: Style.space(1.5)

            // Header row
            RowLayout {
                Layout.fillWidth: true
                spacing: Style.space(1)

                Text {
                    text: "Dialhard"
                    textFormat: Text.PlainText
                    color: Commons.Color.foreground || "#e0def4"
                    font.family: Style.font.family
                    font.pixelSize: Style.font.pixelSize + 2
                    font.bold: true
                }

                Rectangle {
                    radius: 4
                    color: Commons.Color.surface || "#26233a"
                    implicitWidth: badgeText.implicitWidth + 10
                    implicitHeight: badgeText.implicitHeight + 4

                    Text {
                        id: badgeText
                        anchors.centerIn: parent
                        textFormat: Text.PlainText
                        text: !root.cliAvailable
                            ? "CLI missing"
                            : (root.hasActiveCall
                                ? "In call"
                                : (root.authenticated ? "Signed in" : "Public"))
                        color: !root.cliAvailable
                            ? (Commons.Color.error || "#eb6f92")
                            : (root.authenticated || root.hasActiveCall
                                ? (Commons.Color.accent || "#9ccfd8")
                                : (Commons.Color.muted || "#908caa"))
                        font.family: Style.font.family
                        font.pixelSize: Math.max(10, Style.font.pixelSize - 2)
                    }
                }

                Item { Layout.fillWidth: true }

                Rectangle {
                    width: 24
                    height: 24
                    radius: 6
                    color: closeMouse.containsMouse ? (Commons.Color.surface || "#26233a") : "transparent"

                    Text {
                        anchors.centerIn: parent
                        text: "\u2715"
                        textFormat: Text.PlainText
                        color: Commons.Color.muted || "#908caa"
                        font.family: Style.font.family
                        font.pixelSize: Style.font.pixelSize
                    }

                    MouseArea {
                        id: closeMouse
                        anchors.fill: parent
                        hoverEnabled: true
                        cursorShape: Qt.PointingHandCursor
                        onClicked: root.close()
                    }
                }
            }

            // Missing CLI notice
            Rectangle {
                visible: !root.cliAvailable
                Layout.fillWidth: true
                implicitHeight: cliHintText.implicitHeight + 14
                radius: 8
                color: Commons.Color.surface || "#26233a"
                border.width: 1
                border.color: Commons.Color.error || "#eb6f92"

                Text {
                    id: cliHintText
                    anchors.fill: parent
                    anchors.margins: 7
                    text: "Install dialhard from github.com/dialhard/dialhard-cli/releases or dialhard.com/developers/cli"
                    textFormat: Text.PlainText
                    wrapMode: Text.WordWrap
                    color: Commons.Color.foreground || "#e0def4"
                    font.family: Style.font.family
                    font.pixelSize: Math.max(11, Style.font.pixelSize - 1)
                }
            }

            // Mode toggle: Browser Dialer vs Callback Call
            RowLayout {
                Layout.fillWidth: true
                spacing: Style.space(1)

                Repeater {
                    model: [
                        { id: "browser", label: "Browser Dialer" },
                        { id: "callback", label: "Callback Call" }
                    ]

                    Rectangle {
                        required property var modelData
                        Layout.fillWidth: true
                        implicitHeight: 28
                        radius: 6
                        color: root.dialMode === modelData.id
                            ? (Commons.Color.accent || "#9ccfd8")
                            : (Commons.Color.surface || "#26233a")

                        Text {
                            anchors.centerIn: parent
                            text: modelData.label
                            textFormat: Text.PlainText
                            font.family: Style.font.family
                            font.pixelSize: Math.max(11, Style.font.pixelSize - 1)
                            font.bold: root.dialMode === modelData.id
                            color: root.dialMode === modelData.id
                                ? (Commons.Color.background || "#191724")
                                : (Commons.Color.foreground || "#e0def4")
                        }

                        MouseArea {
                            anchors.fill: parent
                            cursorShape: Qt.PointingHandCursor
                            onClicked: {
                                root.dialMode = modelData.id;
                                if (modelData.id === "callback" && root.authenticated && root.forwardTargets.length === 0) {
                                    root.loadForwardTargets();
                                }
                            }
                        }
                    }
                }
            }

            // Destination input field
            Rectangle {
                Layout.fillWidth: true
                implicitHeight: 40
                radius: 8
                color: Commons.Color.surface || "#26233a"
                border.width: 1
                border.color: numberInput.activeFocus
                    ? (Commons.Color.accent || "#9ccfd8")
                    : (Commons.Color.outline || "#403d52")

                RowLayout {
                    anchors.fill: parent
                    anchors.leftMargin: 10
                    anchors.rightMargin: 8
                    spacing: 6

                    TextInput {
                        id: numberInput
                        Layout.fillWidth: true
                        color: Commons.Color.foreground || "#e0def4"
                        selectionColor: Commons.Color.accent || "#9ccfd8"
                        font.family: Style.font.family
                        font.pixelSize: Style.font.pixelSize + 2
                        clip: true
                        onTextEdited: root.handleInputEdited(text)
                        Keys.onReturnPressed: root.triggerPrimaryDial()
                        Keys.onEnterPressed: root.triggerPrimaryDial()
                        Keys.onEscapePressed: root.close()

                        Text {
                            anchors.verticalCenter: parent.verticalCenter
                            visible: numberInput.text.length === 0
                            text: root.authenticated ? "+1 415 555 0191 or contact\u2026" : "+81 3 1234 5678"
                            textFormat: Text.PlainText
                            color: Commons.Color.muted || "#6e6a86"
                            font.family: Style.font.family
                            font.pixelSize: Style.font.pixelSize
                        }
                    }

                    Text {
                        visible: root.rawInput.length > 0
                        text: "\u232b"
                        textFormat: Text.PlainText
                        color: Commons.Color.muted || "#908caa"
                        font.family: Style.font.family
                        font.pixelSize: Style.font.pixelSize + 2

                        MouseArea {
                            anchors.fill: parent
                            cursorShape: Qt.PointingHandCursor
                            onClicked: root.backspaceDialKey()
                            onPressAndHold: root.clearComposer()
                        }
                    }
                }
            }

            // Live rate pill
            Rectangle {
                visible: root.rateLoading || root.rateSummary.length > 0
                Layout.fillWidth: true
                implicitHeight: rateLabel.implicitHeight + 10
                radius: 6
                color: Commons.Color.surface || "#26233a"

                Text {
                    id: rateLabel
                    anchors.fill: parent
                    anchors.margins: 5
                    text: root.rateLoading ? "Checking Dialhard rate\u2026" : root.rateSummary
                    textFormat: Text.PlainText
                    elide: Text.ElideRight
                    color: (root.lastRate && !root.lastRate.supported)
                        ? (Commons.Color.error || "#eb6f92")
                        : (Commons.Color.accent || "#9ccfd8")
                    font.family: Style.font.family
                    font.pixelSize: Math.max(11, Style.font.pixelSize - 1)
                }
            }

            // Contact matches (when signed in and searching by name)
            ColumnLayout {
                visible: root.contactMatches.length > 0
                Layout.fillWidth: true
                spacing: 4

                Repeater {
                    model: root.contactMatches

                    Rectangle {
                        required property var modelData
                        Layout.fillWidth: true
                        implicitHeight: 30
                        radius: 6
                        color: contactMouse.containsMouse
                            ? (Commons.Color.surfaceVariant || "#2a273f")
                            : (Commons.Color.surface || "#26233a")

                        RowLayout {
                            anchors.fill: parent
                            anchors.leftMargin: 8
                            anchors.rightMargin: 8

                            Text {
                                Layout.fillWidth: true
                                text: modelData.name
                                textFormat: Text.PlainText
                                elide: Text.ElideRight
                                color: Commons.Color.foreground || "#e0def4"
                                font.family: Style.font.family
                                font.pixelSize: Math.max(11, Style.font.pixelSize - 1)
                            }

                            Text {
                                text: modelData.phoneNumber
                                textFormat: Text.PlainText
                                color: Commons.Color.muted || "#908caa"
                                font.family: Style.font.family
                                font.pixelSize: Math.max(11, Style.font.pixelSize - 1)
                            }
                        }

                        MouseArea {
                            id: contactMouse
                            anchors.fill: parent
                            hoverEnabled: true
                            cursorShape: Qt.PointingHandCursor
                            onClicked: {
                                root.contactMatches = [];
                                root.setDialNumber(modelData.phoneNumber);
                            }
                        }
                    }
                }
            }

            // Callback target picker
            Rectangle {
                visible: root.dialMode === "callback"
                Layout.fillWidth: true
                implicitHeight: targetRow.implicitHeight + 12
                radius: 6
                color: Commons.Color.surface || "#26233a"

                RowLayout {
                    id: targetRow
                    anchors.fill: parent
                    anchors.margins: 6
                    spacing: 6

                    Text {
                        Layout.fillWidth: true
                        textFormat: Text.PlainText
                        elide: Text.ElideRight
                        font.family: Style.font.family
                        font.pixelSize: Math.max(11, Style.font.pixelSize - 1)
                        color: Commons.Color.foreground || "#e0def4"
                        text: !root.authenticated
                            ? "Run `dialhard auth login` to enable Callback calls"
                            : (root.forwardTargets.length === 0
                                ? "No verified forwarding phone found"
                                : ("Ring first: " + root.forwardTargets[root.selectedTargetIndex].label))
                    }

                    Text {
                        visible: root.forwardTargets.length > 1
                        text: "Next \u25be"
                        textFormat: Text.PlainText
                        color: Commons.Color.accent || "#9ccfd8"
                        font.family: Style.font.family
                        font.pixelSize: Math.max(11, Style.font.pixelSize - 1)

                        MouseArea {
                            anchors.fill: parent
                            cursorShape: Qt.PointingHandCursor
                            onClicked: {
                                root.selectedTargetIndex = (root.selectedTargetIndex + 1) % root.forwardTargets.length;
                            }
                        }
                    }
                }
            }

            // Tactile 3x4 DTMF dialpad
            GridLayout {
                Layout.fillWidth: true
                columns: 3
                rowSpacing: 6
                columnSpacing: 6

                Repeater {
                    model: [
                        { key: "1", sub: "" },
                        { key: "2", sub: "ABC" },
                        { key: "3", sub: "DEF" },
                        { key: "4", sub: "GHI" },
                        { key: "5", sub: "JKL" },
                        { key: "6", sub: "MNO" },
                        { key: "7", sub: "PQRS" },
                        { key: "8", sub: "TUV" },
                        { key: "9", sub: "WXYZ" },
                        { key: "*", sub: "+" },
                        { key: "0", sub: "+" },
                        { key: "#", sub: "" }
                    ]

                    Rectangle {
                        required property var modelData
                        Layout.fillWidth: true
                        implicitHeight: 40
                        radius: 8
                        color: padMouse.pressed
                            ? (Commons.Color.accent || "#9ccfd8")
                            : (padMouse.containsMouse
                                ? (Commons.Color.surfaceVariant || "#2a273f")
                                : (Commons.Color.surface || "#26233a"))

                        ColumnLayout {
                            anchors.centerIn: parent
                            spacing: 0

                            Text {
                                Layout.alignment: Qt.AlignHCenter
                                text: modelData.key
                                textFormat: Text.PlainText
                                font.family: Style.font.family
                                font.pixelSize: Style.font.pixelSize + 2
                                font.bold: true
                                color: padMouse.pressed
                                    ? (Commons.Color.background || "#191724")
                                    : (Commons.Color.foreground || "#e0def4")
                            }

                            Text {
                                visible: modelData.sub.length > 0
                                Layout.alignment: Qt.AlignHCenter
                                text: modelData.sub
                                textFormat: Text.PlainText
                                font.family: Style.font.family
                                font.pixelSize: Math.max(8, Style.font.pixelSize - 4)
                                color: padMouse.pressed
                                    ? (Commons.Color.background || "#191724")
                                    : (Commons.Color.muted || "#908caa")
                            }
                        }

                        MouseArea {
                            id: padMouse
                            anchors.fill: parent
                            hoverEnabled: true
                            cursorShape: Qt.PointingHandCursor
                            onClicked: root.appendDialKey(modelData.key)
                            onPressAndHold: {
                                if (modelData.key === "0" || modelData.key === "*") {
                                    root.appendDialKey("+");
                                }
                            }
                        }
                    }
                }
            }

            // Active session banner
            Rectangle {
                visible: root.hasActiveCall
                Layout.fillWidth: true
                implicitHeight: 36
                radius: 8
                color: Commons.Color.surface || "#26233a"
                border.width: 1
                border.color: Commons.Color.accent || "#9ccfd8"

                RowLayout {
                    anchors.fill: parent
                    anchors.leftMargin: 10
                    anchors.rightMargin: 8

                    Text {
                        Layout.fillWidth: true
                        text: root.activeSession
                            ? ("Active: " + root.activeSession.toNumber + " (" + root.activeSession.phase + ")")
                            : ""
                        textFormat: Text.PlainText
                        elide: Text.ElideRight
                        color: Commons.Color.accent || "#9ccfd8"
                        font.family: Style.font.family
                        font.pixelSize: Math.max(11, Style.font.pixelSize - 1)
                    }

                    Rectangle {
                        visible: root.activeSession && root.activeSession.needsBridge === true
                        radius: 6
                        color: Commons.Color.accent || "#9ccfd8"
                        implicitWidth: bridgeLabel.implicitWidth + 14
                        implicitHeight: 24

                        Text {
                            id: bridgeLabel
                            anchors.centerIn: parent
                            text: "Bridge"
                            textFormat: Text.PlainText
                            color: Commons.Color.background || "#191724"
                            font.family: Style.font.family
                            font.pixelSize: Math.max(11, Style.font.pixelSize - 1)
                            font.bold: true
                        }

                        MouseArea {
                            anchors.fill: parent
                            cursorShape: Qt.PointingHandCursor
                            enabled: !root.actionBusy
                            onClicked: root.bridgeDestination()
                        }
                    }

                    Rectangle {
                        radius: 6
                        color: Commons.Color.error || "#eb6f92"
                        implicitWidth: hangupLabel.implicitWidth + 14
                        implicitHeight: 24

                        Text {
                            id: hangupLabel
                            anchors.centerIn: parent
                            text: "End"
                            textFormat: Text.PlainText
                            color: Commons.Color.background || "#191724"
                            font.family: Style.font.family
                            font.pixelSize: Math.max(11, Style.font.pixelSize - 1)
                            font.bold: true
                        }

                        MouseArea {
                            anchors.fill: parent
                            cursorShape: Qt.PointingHandCursor
                            onClicked: root.endActiveSession()
                        }
                    }
                }
            }

            // Primary action bar
            RowLayout {
                Layout.fillWidth: true
                spacing: Style.space(1)

                Rectangle {
                    implicitWidth: 38
                    implicitHeight: 38
                    radius: 8
                    color: plusMouse.containsMouse
                        ? (Commons.Color.surfaceVariant || "#2a273f")
                        : (Commons.Color.surface || "#26233a")

                    Text {
                        anchors.centerIn: parent
                        text: "+"
                        textFormat: Text.PlainText
                        color: Commons.Color.foreground || "#e0def4"
                        font.family: Style.font.family
                        font.pixelSize: Style.font.pixelSize + 3
                        font.bold: true
                    }

                    MouseArea {
                        id: plusMouse
                        anchors.fill: parent
                        hoverEnabled: true
                        cursorShape: Qt.PointingHandCursor
                        onClicked: root.appendDialKey("+")
                    }
                }

                Rectangle {
                    Layout.fillWidth: true
                    implicitHeight: 38
                    radius: 8
                    opacity: (root.actionBusy || !root.cliAvailable || !Model.isValidE164(root.normalizedNumber)) ? 0.55 : 1.0
                    color: Commons.Color.accent || "#9ccfd8"

                    Text {
                        anchors.centerIn: parent
                        textFormat: Text.PlainText
                        text: root.actionBusy
                            ? "Working\u2026"
                            : (root.dialMode === "callback" ? "Start Callback Call" : "Open in Dialhard")
                        color: Commons.Color.background || "#191724"
                        font.family: Style.font.family
                        font.pixelSize: Style.font.pixelSize
                        font.bold: true
                    }

                    MouseArea {
                        anchors.fill: parent
                        cursorShape: Qt.PointingHandCursor
                        enabled: !root.actionBusy && root.cliAvailable
                        onClicked: root.triggerPrimaryDial()
                    }
                }
            }

            // Status / feedback footer
            Text {
                visible: root.statusMessage.length > 0
                Layout.fillWidth: true
                text: root.statusMessage
                textFormat: Text.PlainText
                wrapMode: Text.WordWrap
                color: root.statusError
                    ? (Commons.Color.error || "#eb6f92")
                    : (Commons.Color.muted || "#908caa")
                font.family: Style.font.family
                font.pixelSize: Math.max(10, Style.font.pixelSize - 2)
            }
        }
    }
}
