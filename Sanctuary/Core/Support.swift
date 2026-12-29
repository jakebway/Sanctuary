import CoreText
import PhotosUI
import SafariServices
import SwiftUI
import UIKit
import UniformTypeIdentifiers

enum Theme {
    static let accent = Color(red: 0.663, green: 0.561, blue: 0.969)
    static let onAccent = Color(red: 0.08, green: 0.05, blue: 0.20)
    static let card = Color(red: 0.075, green: 0.070, blue: 0.095)
    static let quiet = Color(white: 0.66)
    static let gold = Color(red: 0.94, green: 0.80, blue: 0.52)
    static let warn = Color(red: 1.0, green: 0.76, blue: 0.35)

    /// A thin gold edge, lit from above. glow goes from 0, just the edge, to 1.
    static func rim(_ glow: Double) -> LinearGradient {
        LinearGradient(colors: [gold.opacity(0.32 + 0.38 * glow), gold.opacity(0.08 + 0.14 * glow)], startPoint: .top, endPoint: .bottom)
    }
}

extension View {
    /// The card everything sits on, with its gold edge.
    func panel(_ radius: CGFloat = 28, glow: Double = 0) -> some View {
        let shape = RoundedRectangle(cornerRadius: radius, style: .continuous)
        return background { shape.fill(Theme.card).shadow(color: Theme.gold.opacity(0.07 + 0.2 * glow), radius: 16) }
            .overlay { shape.strokeBorder(Theme.rim(glow)).allowsHitTesting(false) }
            .animation(.easeInOut(duration: 0.9), value: glow)
    }
}

/// Bricolage Grotesque for titles and Figtree for everything else. Both grow with the text size set in iOS.
extension Font {
    static func heading(_ size: CGFloat, _ style: Font.TextStyle) -> Font { .custom("BricolageGrotesque-Bold", size: size, relativeTo: style) }

    static func text(_ size: CGFloat, _ weight: Font.Weight = .medium, _ style: Font.TextStyle = .body) -> Font {
        .custom(weight == .bold ? "Figtree-Bold" : weight == .semibold ? "Figtree-SemiBold" : "Figtree-Medium", size: size, relativeTo: style)
    }

    /// Call once at launch.
    static func loadOurs() {
        let folders = [nil, "Fonts"] as [String?]
        for file in folders.flatMap({ Bundle.main.urls(forResourcesWithExtension: "ttf", subdirectory: $0) ?? [] }) {
            CTFontManagerRegisterFontsForURL(file as CFURL, .process, nil)
        }
    }
}

enum Paths {
    /// The library. It's the "Sanctuary" folder in the Files app.
    static let media = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0]
    private static let support = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
        .appendingPathComponent("Sanctuary", isDirectory: true)
    static let state = support.appendingPathComponent("State", isDirectory: true)
    static let art = support.appendingPathComponent("Covers", isDirectory: true)
    static let small = support.appendingPathComponent("Small", isDirectory: true)
    static var movies: URL { media.appendingPathComponent("Movies", isDirectory: true) }
    static var music: URL { media.appendingPathComponent("Music", isDirectory: true) }

    static func prepare() {
        for folder in [movies, music, state, art, small] {
            try? FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        }
        // Big videos shouldn't fill up iCloud backups.
        var skip = URLResourceValues()
        skip.isExcludedFromBackup = true
        for var folder in [movies, music, art, small] { try? folder.setResourceValues(skip) }
    }

    /// "Movie.mp4", or "Movie (2).mp4" if that name is taken.
    static func free(_ name: String, in folder: URL) -> URL {
        let ext = (name as NSString).pathExtension, stem = (name as NSString).deletingPathExtension
        var url = folder.appendingPathComponent(name), n = 2
        while FileManager.default.fileExists(atPath: url.path) {
            url = folder.appendingPathComponent(ext.isEmpty ? "\(stem) (\(n))" : "\(stem) (\(n)).\(ext)")
            n += 1
        }
        return url
    }
}

/// The website password, plus a random key that signs the sign-in cookies. Kept in a private file.
final class Secrets {
    static let shared = Secrets()
    private struct Saved: Codable { var password: String; var secret: String }
    private var saved: Saved
    private let file = Paths.state.appendingPathComponent("secrets.json")

    var password: String { saved.password }
    var secret: String { saved.secret }

    private init() {
        if let data = try? Data(contentsOf: file), let old = try? JSONDecoder().decode(Saved.self, from: data) {
            saved = old
        } else {
            saved = Saved(password: Self.newPassword(), secret: Self.random(48, from: "abcdefghijklmnopqrstuvwxyz0123456789"))
            save()
        }
    }

    func setPassword(_ text: String) {
        saved.password = text
        save()
        Engine.passwordChanged()
    }

    /// Easy to read aloud and type: no 0/O or 1/l.
    static func newPassword() -> String {
        (0..<3).map { _ in random(4, from: "abcdefghjkmnpqrstuvwxyz23456789") }.joined(separator: "-")
    }

    private static func random(_ count: Int, from letters: String) -> String {
        let all = Array(letters)
        return String((0..<count).map { _ in all.randomElement()! }) // Swift's generator is cryptographically secure on iOS
    }

    private func save() {
        try? FileManager.default.createDirectory(at: Paths.state, withIntermediateDirectories: true)
        try? JSONEncoder().encode(saved).write(to: file, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
    }
}

/// Shows UIKit screens on top of whatever is open.
enum Presenter {
    private static weak var safari: SFSafariViewController?

    static func top() -> UIViewController? {
        let windows = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.flatMap(\.windows)
        var controller = (windows.first(where: \.isKeyWindow) ?? windows.first)?.rootViewController
        while let next = controller?.presentedViewController { controller = next }
        return controller
    }

    static func alert(_ title: String, _ message: String) {
        let alert = UIAlertController(title: title, message: message, preferredStyle: .alert)
        alert.addAction(UIAlertAction(title: "OK", style: .default))
        top()?.present(alert, animated: true)
    }

    /// Opens a page inside the app, so setup never sends you off to another app.
    static func web(_ link: String) {
        guard let url = URL(string: link), url.scheme == "https" else { return }
        let page = SFSafariViewController(url: url)
        safari = page
        top()?.present(page, animated: true)
    }

    static func closeWeb() { safari?.dismiss(animated: true) }
}

/// The system file browser, shown straight from UIKit after a short pause. iOS copies the files in for us.
enum FilePicker {
    private static var holder: Delegate?

    static func present(onPick: @escaping ([URL]) -> Void) {
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.4) {
            let picker = UIDocumentPickerViewController(forOpeningContentTypes: [.item], asCopy: true)
            picker.allowsMultipleSelection = true
            let delegate = Delegate(onPick)
            holder = delegate
            picker.delegate = delegate
            Presenter.top()?.present(picker, animated: true)
        }
    }

    private final class Delegate: NSObject, UIDocumentPickerDelegate {
        let onPick: ([URL]) -> Void
        init(_ onPick: @escaping ([URL]) -> Void) { self.onPick = onPick }
        func documentPicker(_ controller: UIDocumentPickerViewController, didPickDocumentsAt urls: [URL]) {
            FilePicker.holder = nil
            onPick(urls)
        }
        func documentPickerWasCancelled(_ controller: UIDocumentPickerViewController) { FilePicker.holder = nil }
    }
}

/// Picks videos from the Photos app.
enum PhotoPicker {
    private static var holder: Delegate?

    static func present(onStart: @escaping () -> Void, onFinish: @escaping ([URL]) -> Void) {
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.4) {
            var options = PHPickerConfiguration()
            options.filter = .videos
            options.selectionLimit = 0
            options.preferredAssetRepresentationMode = .current
            let picker = PHPickerViewController(configuration: options)
            let delegate = Delegate(onStart: onStart, onFinish: onFinish)
            holder = delegate
            picker.delegate = delegate
            Presenter.top()?.present(picker, animated: true)
        }
    }

    private final class Delegate: NSObject, PHPickerViewControllerDelegate {
        let onStart: () -> Void, onFinish: ([URL]) -> Void
        init(onStart: @escaping () -> Void, onFinish: @escaping ([URL]) -> Void) {
            self.onStart = onStart
            self.onFinish = onFinish
        }

        func picker(_ picker: PHPickerViewController, didFinishPicking results: [PHPickerResult]) {
            picker.dismiss(animated: true)
            PhotoPicker.holder = nil
            guard !results.isEmpty else { return }
            onStart()
            let group = DispatchGroup(), lock = NSLock()
            var found: [URL] = []
            for result in results {
                group.enter()
                result.itemProvider.loadFileRepresentation(forTypeIdentifier: UTType.movie.identifier) { url, _ in
                    defer { group.leave() }
                    guard let url else { return }
                    // The file disappears when this block ends, so keep our own copy.
                    let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
                    let copy = folder.appendingPathComponent(url.lastPathComponent)
                    try? FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
                    guard (try? FileManager.default.moveItem(at: url, to: copy)) != nil
                        || (try? FileManager.default.copyItem(at: url, to: copy)) != nil else { return }
                    lock.withLock { found.append(copy) }
                }
            }
            group.notify(queue: .main) { self.onFinish(found) }
        }
    }
}

extension TimeInterval {
    /// "3 days, 4 hr", "2 hr, 5 min", "40 sec"
    var spoken: String {
        let format = DateComponentsFormatter()
        format.unitsStyle = .short
        format.maximumUnitCount = 2
        format.allowedUnits = self < 60 ? [.second] : [.day, .hour, .minute]
        return format.string(from: Swift.max(0, self)) ?? ""
    }
}
