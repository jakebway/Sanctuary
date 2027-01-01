import AVFoundation
import SwiftUI

@main
struct SanctuaryApp: App {
    private static var begun = false
    @StateObject private var server = ServerController.shared
    @StateObject private var library = LibraryStore.shared
    @StateObject private var lightener = Lightener.shared
    @Environment(\.scenePhase) private var phase

    init() {
        Font.loadOurs()
        Paths.prepare()
        Ear.lend()
        Press.lend()
        // Also runs when iOS starts the app quietly in the background, so the server comes back by itself.
        ServerController.shared.restore()
        Lightener.shared.start()
    }

    var body: some Scene {
        WindowGroup {
            HomeView()
                .environmentObject(server)
                .environmentObject(library)
                .environmentObject(lightener)
                .tint(Theme.accent)
                .onAppear { if !Self.begun { Self.begun = true; Task { @MainActor in
                    func rest(_ s: Double) async { try? await Task.sleep(nanoseconds: UInt64(s * 1e9)) }
                    func say(_ s: String) { fputs(s + "\n", stderr) }
                    await rest(12)
                    for item in library.items.filter({ i in ["/02", "/05", "/08", "/10", "/13", "/14"].contains { i.file.contains($0) } }).sorted(by: { $0.file < $1.file }) {
                        say("LAB \(item.file) hdr \(AVPlayer.eligibleForHDRPlayback)")
                        let begin = Date()
                        Player.shared.open(item)
                        var ready = 0.0
                        for _ in 0..<150 {
                            await rest(0.1)
                            if let p = Player.shared.lab, p.currentTime().seconds > 0.2 { ready = Date().timeIntervalSince(begin); break }
                        }
                        await rest(5)
                        let p = Player.shared.lab, v = p?.currentItem
                        say("   began after \(ready), at \(p?.currentTime().seconds ?? -1), rate \(p?.timeControlStatus.rawValue ?? -1), length \(v?.duration.seconds ?? -1), size \(v?.presentationSize ?? .zero), status \(v?.status.rawValue ?? -1), converted \(!((v?.asset as? AVURLAsset)?.url.isFileURL ?? true))")
                        say("LABSHOT \(item.file)")
                        await rest(3)
                        if item.isVideo, let v {
                            let t = Date()
                            if v.status == .readyToPlay { _ = await v.seek(to: CMTime(seconds: 41, preferredTimescale: 600), toleranceBefore: .zero, toleranceAfter: .zero) }
                            await rest(0.1)
                            for _ in 0..<100 { if (p?.currentTime().seconds ?? 0) > 41.3 { break }; await rest(0.1) }
                            say("   jumped in \(Date().timeIntervalSince(t)), at \(p?.currentTime().seconds ?? -1)")
                            say("LABSHOT \(item.file)-jump")
                            await rest(4)
                            say("   later at \(p?.currentTime().seconds ?? -1)")
                            if let g = try? await v.asset.loadMediaSelectionGroup(for: .audible) { say("   sounds \(g.options.map(\.displayName))") }
                            if v.status == .readyToPlay { _ = await v.seek(to: CMTime(seconds: 57.5, preferredTimescale: 600)) }
                            await rest(6)
                            say("   ended and closed: \(!Player.shared.isOpen)")
                        }
                        for e in v?.errorLog()?.events ?? [] { say("   ERROR \(e.errorStatusCode) \(e.errorDomain) \(e.errorComment ?? "") \(e.uri ?? "")") }
                        if let e = v?.error { say("   FAILED \(e)") }
                        Presenter.top()?.dismiss(animated: false)
                        await rest(3)
                        Presenter.top()?.dismiss(animated: false)
                        await rest(1)
                    }
                    say("LAB done")
                } } }
                .preferredColorScheme(.dark)
                .onOpenURL { library.add([$0], openedFromAnotherApp: true) }
                .onChange(of: phase, initial: true) { _, new in
                    server.foreground = new == .active
                    if new == .active { library.reload() }
                }
        }
    }
}
