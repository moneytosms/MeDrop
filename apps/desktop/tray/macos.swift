import AppKit
import Foundation

// Run only by explicit request, in the logged-in user's graphical session.
final class Tray: NSObject, NSApplicationDelegate {
    let executable: String
    let state: String?
    private var item: NSStatusItem?
    private var children: [Process] = []

    init(executable: String, state: String?) {
        self.executable = executable
        self.state = state
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        let status = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        status.button?.title = "Share"
        status.button?.toolTip = "Device Share"
        let menu = NSMenu()
        for (title, action) in [
            ("Quick Share", #selector(quick)),
            ("Open Device Share", #selector(openDesktop)),
            ("Quit Tray", #selector(quit))
        ] {
            if title == "Quit Tray" { menu.addItem(.separator()) }
            let entry = NSMenuItem(title: title, action: action, keyEquivalent: "")
            entry.target = self
            menu.addItem(entry)
        }
        status.menu = menu
        item = status
    }

    @objc private func quick() { openWindow(quick: true) }
    @objc private func openDesktop() { openWindow(quick: false) }
    @objc private func quit() { NSApp.terminate(nil) }

    private func openWindow(quick: Bool) {
        children.removeAll { !$0.isRunning }
        guard children.count < 4 else {
            showError("Close a sharing window before opening another.")
            return
        }
        let process = Process()
        process.executableURL = URL(fileURLWithPath: executable)
        process.arguments = (state.map { ["--state", $0] } ?? []) + (quick ? ["--quick-share"] : [])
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

let args = Array(CommandLine.arguments.dropFirst())
if args == ["--help"] {
    print("Usage: device-share-tray /absolute/path/to/desktop [--state /absolute/path] [--check]")
    exit(0)
}
let check = args.last == "--check"
let parameters = check ? Array(args.dropLast()) : args
let fileManager = FileManager.default
guard (parameters.count == 1 || (parameters.count == 3 && parameters[1] == "--state" && parameters[2].hasPrefix("/"))),
      let executable = parameters.first, executable.hasPrefix("/"),
      fileManager.isExecutableFile(atPath: executable),
      (try? URL(fileURLWithPath: executable).resourceValues(forKeys: [.isRegularFileKey]).isRegularFile) == true
else {
    fputs("Specify an absolute path to the executable, plus optional --state /absolute/path.\n", stderr)
    exit(2)
}
if check {
    print("Tray arguments validated; AppKit session and native UI are not checked.")
    exit(0)
}
let app = NSApplication.shared
app.setActivationPolicy(.accessory)
let tray = Tray(executable: executable, state: parameters.count == 3 ? parameters[2] : nil)
app.delegate = tray
withExtendedLifetime(tray) { app.run() }
