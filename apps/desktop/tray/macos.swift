import AppKit
import Foundation
import Carbon

private struct TraySnapshot: Decodable {
    struct Counts: Decodable {
        let active, queued, paused, recent_finished: Int
        var valid: Bool { [active, queued, paused, recent_finished].allSatisfy { (0...10000).contains($0) } }
    }
    struct Target: Decodable {
        let display_peer, fingerprint, revision: String
        var valid: Bool {
            !display_peer.isEmpty && display_peer.utf8.count <= 1024 &&
            display_peer.unicodeScalars.allSatisfy { (32...126).contains($0.value) } &&
            [fingerprint, revision].allSatisfy { $0.utf8.count == 64 && $0.range(of: "^[a-f0-9]{64}$", options: .regularExpression) != nil }
        }
    }
    let daemon_online: Bool
    let transfers: Counts?
    let pending_incoming: Int?
    let pause_target: Target?
    var valid: Bool {
        (transfers?.valid ?? true) && (pending_incoming.map { (0...10000).contains($0) } ?? true) &&
        (pause_target?.valid ?? true) && (daemon_online || (transfers == nil && pending_incoming == nil && pause_target == nil))
    }
}

// Fixed three-modifier chords avoid bare keys, Command-Space, and the
// Control-Option VoiceOver modifiers. F12 and ordinary typing are excluded.
private struct MacHotkeySpec {
    let label: String
    let key: UInt32
    let modifiers: UInt32
    static func parse(_ raw: String) -> MacHotkeySpec? {
        let parts = raw.lowercased().split(separator: "+", omittingEmptySubsequences: false).map(String.init)
        guard parts.count == 4, parts[0] == "cmd", parts[2] == "shift" else { return nil }
        let modifiers: UInt32
        switch parts[1] {
        case "ctrl": modifiers = UInt32(cmdKey | controlKey | shiftKey)
        case "option": modifiers = UInt32(cmdKey | optionKey | shiftKey)
        default: return nil
        }
        let keys: [String: UInt32] = ["space": UInt32(kVK_Space), "f8": UInt32(kVK_F8),
                                      "f9": UInt32(kVK_F9), "f10": UInt32(kVK_F10), "f11": UInt32(kVK_F11)]
        guard let key = keys[parts[3]] else { return nil }
        return MacHotkeySpec(label: parts.joined(separator: "+"), key: key, modifiers: modifiers)
    }
}

// Run only by explicit request, in the logged-in user's graphical session.
private final class Tray: NSObject, NSApplicationDelegate {
    let executable: String
    let state: String?
    private let hotkeySpec: MacHotkeySpec?
    private static let hotkeySignature = OSType(0x4D445250) // "MDRP"
    private var hotkeyRef: EventHotKeyRef?
    private var eventHandlerRef: EventHandlerRef?
    private var lastShortcutLaunch: TimeInterval = -10
    private let hotkeyRow = NSMenuItem(title: "Quick Share shortcut not registered", action: nil, keyEquivalent: "")
    private var item: NSStatusItem?
    private var children: [Process] = []
    private var snapshot: TraySnapshot?
    private var busy = false
    private var timer: Timer?
    private let statusRow = NSMenuItem(title: "Querying local daemon…", action: nil, keyEquivalent: "")
    private let transfersRow = NSMenuItem(title: "Transfers unavailable", action: nil, keyEquivalent: "")
    private let incomingRow = NSMenuItem(title: "Incoming requests unavailable", action: nil, keyEquivalent: "")
    private let pauseRow = NSMenuItem(title: "Pause automatic clipboard target…", action: #selector(pauseTarget), keyEquivalent: "")

    init(executable: String, state: String?, hotkey: MacHotkeySpec?) {
        self.executable = executable
        self.state = state
        self.hotkeySpec = hotkey
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        let status = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        status.button?.title = "Share"
        status.button?.toolTip = "Device Share"
        let menu = NSMenu()
        menu.autoenablesItems = false
        for row in [statusRow, transfersRow, incomingRow] {
            row.isEnabled = false
            menu.addItem(row)
        }
        menu.addItem(.separator())
        pauseRow.target = self
        pauseRow.isEnabled = false
        for (title, action) in [
            ("Quick Share", #selector(quick)),
            ("Open transfers", #selector(openDesktop)),
            ("Open Inbox", #selector(openInbox)),
            ("Refresh status", #selector(refresh)),
            ("Quit Tray", #selector(quit))
        ] {
            if title == "Quit Tray" { menu.addItem(.separator()) }
            let entry = NSMenuItem(title: title, action: action, keyEquivalent: "")
            entry.target = self
            menu.addItem(entry)
        }
        menu.insertItem(pauseRow, at: menu.items.count - 2)
        if hotkeySpec != nil {
            hotkeyRow.isEnabled = false
            menu.insertItem(hotkeyRow, at: menu.items.count - 2)
        }
        status.menu = menu
        item = status
        if let shortcut = hotkeySpec { registerShortcut(shortcut) }
        refresh()
        timer = Timer.scheduledTimer(withTimeInterval: 15, repeats: true) { [weak self] _ in self?.refresh() }
    }

    @objc private func quick() { openWindow(quick: true) }
    @objc private func openDesktop() { openWindow(quick: false) }
    @objc private func openInbox() { openWindow(quick: false, inbox: true) }
    @objc private func quit() { timer?.invalidate(); unregisterShortcut(); NSApp.terminate(nil) }
    func applicationWillTerminate(_ notification: Notification) { unregisterShortcut() }

    private func unregisterShortcut() {
        if let hotkeyRef = hotkeyRef { UnregisterEventHotKey(hotkeyRef); self.hotkeyRef = nil }
        if let eventHandlerRef = eventHandlerRef { RemoveEventHandler(eventHandlerRef); self.eventHandlerRef = nil }
    }

    private func registerShortcut(_ spec: MacHotkeySpec) {
        // Carbon registers only this key combination, with press/release
        // events. No event tap, global key monitor or Accessibility grant.
        let handler: EventHandlerUPP = { _, event, opaque in
            guard let event = event, let opaque = opaque else { return OSStatus(eventNotHandledErr) }
            var keyID = EventHotKeyID(signature: 0, id: 0)
            let decoded = GetEventParameter(event, EventParamName(kEventParamDirectObject),
                                            EventParamType(typeEventHotKeyID), nil,
                                            MemoryLayout<EventHotKeyID>.size, nil, &keyID)
            guard decoded == noErr, keyID.signature == Tray.hotkeySignature, keyID.id == 1 else {
                return OSStatus(eventNotHandledErr)
            }
            let kind = GetEventKind(event)
            if kind == UInt32(kEventHotKeyPressed) { return noErr }
            guard kind == UInt32(kEventHotKeyReleased) else { return OSStatus(eventNotHandledErr) }
            let tray = Unmanaged<Tray>.fromOpaque(opaque).takeUnretainedValue()
            let now = ProcessInfo.processInfo.systemUptime
            if now - tray.lastShortcutLaunch >= 0.25 {
                tray.lastShortcutLaunch = now
                tray.quick()
            }
            return noErr
        }
        let events = [EventTypeSpec(eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyPressed)),
                      EventTypeSpec(eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyReleased))]
        let target = GetApplicationEventTarget()
        let installed = InstallEventHandler(target, handler, events.count, events,
                                           Unmanaged.passUnretained(self).toOpaque(), &eventHandlerRef)
        guard installed == noErr, eventHandlerRef != nil else {
            unregisterShortcut()
            hotkeyRow.title = "Shortcut unavailable"
            showError("Could not install the shortcut handler. Quick Share remains available in the tray.")
            return
        }
        let id = EventHotKeyID(signature: Self.hotkeySignature, id: 1)
        let registered = RegisterEventHotKey(spec.key, spec.modifiers, id, target,
                                             OptionBits(kEventHotKeyExclusive), &hotkeyRef)
        guard registered == noErr, hotkeyRef != nil else {
            unregisterShortcut()
            hotkeyRow.title = "Shortcut unavailable; choose another"
            showError("Could not register that shortcut. It may conflict with another application or system binding. Quit and use another supported combination.")
            return
        }
        hotkeyRow.title = "Shortcut registered: " + spec.label
    }

    private func control(_ args: [String], timeout: TimeInterval) -> Data? {
        let process = Process()
        let output = Pipe()
        let done = DispatchSemaphore(value: 0)
        process.executableURL = URL(fileURLWithPath: executable)
        process.arguments = (state.map { ["--state", $0] } ?? []) + args
        process.standardOutput = output
        process.standardError = FileHandle.nullDevice
        process.terminationHandler = { _ in done.signal() }
        do { try process.run() } catch { return nil }
        if done.wait(timeout: .now() + timeout) == .timedOut {
            if process.isRunning { process.terminate() }
            _ = done.wait(timeout: .now() + 1)
            return nil
        }
        let data = output.fileHandleForReading.readDataToEndOfFile()
        return process.terminationStatus == 0 && data.count <= 32768 ? data : nil
    }
    @objc private func refresh() {
        guard !busy else { return }
        busy = true
        pauseRow.isEnabled = false
        DispatchQueue.global(qos: .utility).async { [weak self] in
            guard let self = self else { return }
            let value = self.control(["--tray-status"], timeout: 7).flatMap {
                try? JSONDecoder().decode(TraySnapshot.self, from: $0)
            }
            DispatchQueue.main.async { [weak self] in self?.render(value?.valid == true ? value : nil) }
        }
    }
    private func render(_ value: TraySnapshot?) {
        snapshot = value
        busy = false
        statusRow.title = value?.daemon_online == true ? "Daemon online" : "Daemon unavailable"
        if let c = value?.transfers {
            transfersRow.title = "Active \(c.active) · Queued \(c.queued) · Paused \(c.paused) · Finished (created last 24h) \(c.recent_finished)"
        } else { transfersRow.title = "Transfers unavailable" }
        incomingRow.title = value?.pending_incoming.map { "Pending incoming approvals: \($0)" } ?? "Incoming requests unavailable"
        pauseRow.isEnabled = value?.pause_target != nil
    }
    @objc private func pauseTarget() {
        guard !busy, let target = snapshot?.pause_target, target.valid else { return }
        let alert = NSAlert()
        alert.messageText = "Pause this exact automatic clipboard target?"
        alert.informativeText = "\(target.display_peer)\nFull fingerprint: \(target.fingerprint)\nPending automatic offers are cancelled; retrieved text cannot be recalled. Manual offers are unchanged."
        alert.addButton(withTitle: "Cancel")
        alert.addButton(withTitle: "Pause")
        guard alert.runModal() == .alertSecondButtonReturn, !busy else { return }
        busy = true
        pauseRow.isEnabled = false
        DispatchQueue.global(qos: .utility).async { [weak self] in
            guard let self = self else { return }
            let data = self.control(["--tray-pause", "--tray-pin", target.fingerprint, "--tray-revision", target.revision], timeout: 17)
            let receipt = data.flatMap { String(data: $0, encoding: .utf8) }?.trimmingCharacters(in: .whitespacesAndNewlines)
            let confirmed = receipt == "{\"state\":\"paused\"}"
            DispatchQueue.main.async { [weak self] in
                guard let self = self else { return }
                self.busy = false
                if !confirmed { self.showError("Pause unconfirmed; review current status before retrying.") }
                self.refresh()
            }
        }
    }

    private func openWindow(quick: Bool, inbox: Bool = false) {
        children.removeAll { !$0.isRunning }
        guard children.count < 4 else {
            showError("Close a sharing window before opening another.")
            return
        }
        let process = Process()
        process.executableURL = URL(fileURLWithPath: executable)
        process.arguments = (state.map { ["--state", $0] } ?? []) + (quick ? ["--quick-share"] : inbox ? ["--open-inbox"] : [])
        do {
            try process.run()
            children.append(process)
        } catch {
            showError("Could not open Device Share: \(error.localizedDescription)")
        }
    }

    private func showError(_ message: String) {
        let alert = NSAlert()
        alert.messageText = message
        alert.runModal()
    }
}

private let args = Array(CommandLine.arguments.dropFirst())
if args == ["--help"] {
    print("Usage: device-share-tray /absolute/path/to/desktop [--state /absolute/path] [--hotkey cmd+ctrl+shift+space] [--check]")
    exit(0)
}
private let fileManager = FileManager.default
guard let executable = args.first, executable.hasPrefix("/"), fileManager.isExecutableFile(atPath: executable),
      (try? URL(fileURLWithPath: executable).resourceValues(forKeys: [.isRegularFileKey]).isRegularFile) == true else {
    fputs("Specify the absolute installed desktop executable.\n", stderr)
    exit(2)
}
private var state: String?
private var shortcut: MacHotkeySpec?
private var check = false
private var i = 1
while i < args.count {
    switch args[i] {
    case "--state":
        guard state == nil, i + 1 < args.count, args[i+1].hasPrefix("/") else {
            fputs("Specify one absolute state path.\n", stderr); exit(2)
        }
        state = args[i+1]
        i += 2
    case "--hotkey":
        guard shortcut == nil, i + 1 < args.count, let parsed = MacHotkeySpec.parse(args[i+1]) else {
            fputs("Shortcut must be cmd+ctrl+shift or cmd+option+shift with space or f8–f11.\n", stderr); exit(2)
        }
        shortcut = parsed
        i += 2
    case "--check":
        guard !check else { fputs("Duplicate --check.\n", stderr); exit(2) }
        check = true
        i += 1
    default:
        fputs("Unsupported or duplicate tray argument.\n", stderr)
        exit(2)
    }
}
if check {
    print("Tray arguments validated; no tray item or global shortcut registered.")
    exit(0)
}
let app = NSApplication.shared
app.setActivationPolicy(.accessory)
private let tray = Tray(executable: executable, state: state, hotkey: shortcut)
app.delegate = tray
withExtendedLifetime(tray) { app.run() }
