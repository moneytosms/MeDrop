import AppKit
import Foundation

@objc(ShareViewController)
final class ShareViewController: NSViewController {
    private static let maxSharedItems = 256
    private static let fileURLType = "public.file-url"
    private static let errorDomain = "dev.deviceshare.desktop.share-extension"

    private var handled = false

    override func loadView() {
        view = NSView(frame: .zero)
    }

    override func viewDidAppear() {
        super.viewDidAppear()
        guard !handled else { return }
        handled = true
        forwardSharedFiles()
    }

    private func forwardSharedFiles() {
        guard let context = extensionContext else { return }
        guard let appURL = containingAppURL() else {
            cancel(context, code: 1, message: "Could not locate MeDrop.app.")
            return
        }
        let items = context.inputItems as? [NSExtensionItem] ?? []
        let providers = items.flatMap { $0.attachments ?? [] }
            .filter { $0.hasItemConformingToTypeIdentifier(Self.fileURLType) }
        guard !providers.isEmpty else {
            cancel(context, code: 2, message: "Select local files or folders to share with MeDrop.")
            return
        }
        if providers.count > Self.maxSharedItems {
            cancel(context, code: 3, message: "Choose between 1 and 256 local files or folders.")
            return
        }

        let group = DispatchGroup()
        var collected: [(Int, URL)] = []
        for (index, provider) in providers.enumerated() {
            group.enter()
            provider.loadItem(forTypeIdentifier: Self.fileURLType, options: nil) { item, _ in
                let url = Self.fileURL(from: item)
                DispatchQueue.main.async {
                    if let url = url {
                        collected.append((index, url))
                    }
                    group.leave()
                }
            }
        }

        group.notify(queue: .main) { [weak self] in
            guard let self = self else { return }
            let urls = Self.deduplicated(collected)
            guard !urls.isEmpty else {
                self.cancel(context, code: 2, message: "Select local files or folders to share with MeDrop.")
                return
            }
            guard urls.count <= Self.maxSharedItems else {
                self.cancel(context, code: 3, message: "Choose between 1 and 256 local files or folders.")
                return
            }
            self.open(urls, with: appURL, context: context)
        }
    }

    private func open(_ urls: [URL], with appURL: URL, context: NSExtensionContext) {
        if #available(macOS 10.15, *) {
            let config = NSWorkspace.OpenConfiguration()
            config.activates = true
            NSWorkspace.shared.open(urls, withApplicationAt: appURL, configuration: config) { _, error in
                DispatchQueue.main.async {
                    if let error = error {
                        context.cancelRequest(withError: error)
                    } else {
                        context.completeRequest(returningItems: nil, completionHandler: nil)
                    }
                }
            }
        } else {
            do {
                try NSWorkspace.shared.open(urls, withApplicationAt: appURL, options: [], configuration: [:])
                context.completeRequest(returningItems: nil, completionHandler: nil)
            } catch {
                context.cancelRequest(withError: error)
            }
        }
    }

    private func containingAppURL() -> URL? {
        // MeDrop.app/Contents/PlugIns/MeDropShareExtension.appex
        let appURL = Bundle.main.bundleURL
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
        return appURL.pathExtension == "app" ? appURL : nil
    }

    private func cancel(_ context: NSExtensionContext, code: Int, message: String) {
        let error = NSError(domain: Self.errorDomain, code: code, userInfo: [
            NSLocalizedDescriptionKey: message
        ])
        context.cancelRequest(withError: error)
    }

    private static func fileURL(from item: NSSecureCoding?) -> URL? {
        if let url = item as? URL {
            return url.isFileURL ? url : nil
        }
        if let data = item as? Data,
           let url = URL(dataRepresentation: data, relativeTo: nil) {
            return url.isFileURL ? url : nil
        }
        if let text = item as? String,
           let url = URL(string: text),
           url.isFileURL {
            return url
        }
        return nil
    }

    private static func deduplicated(_ items: [(Int, URL)]) -> [URL] {
        var seen = Set<String>()
        var result: [URL] = []
        for (_, url) in items.sorted(by: { $0.0 < $1.0 }) {
            let key = url.standardizedFileURL.path
            if seen.insert(key).inserted {
                result.append(url)
            }
        }
        return result
    }
}
