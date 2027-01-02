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
                    @MainActor func state() async {
                        guard let p = Player.shared.lab, let v = p.currentItem else { return say("   nothing open") }
                        let g = try? await v.asset.loadMediaSelectionGroup(for: .legible)
                        let o = g.flatMap { v.currentMediaSelection.selectedMediaOption(in: $0) }
                        say("   at \(p.currentTime().seconds) rate \(p.timeControlStatus.rawValue) menu \(g?.options.map { "\($0.displayName)|\(Player.labTitle($0) ?? "-")" } ?? []) ticked \(o?.displayName ?? "none") store \(Player.shared.labChosen)")
                    }
                    await rest(12)
                    _ = try? await Engine.ask("POST", "/api/choices", "{\"caption-auto\": true, \"caption-language\": \"en\"}")
                    for item in library.items where item.file.contains("/09") {
                        say("LAB \(item.file)")
                        func add(_ n: String) async {
                            var srt = ""
                            for i in stride(from: 0, to: 58, by: 2) { srt += String(format: "%d\n00:00:%02d,000 --> 00:00:%02d,000\n\(n) %d to %d\n\n", i / 2 + 1, i, i + 2, i, i + 2) }
                            do { _ = try await Engine.ask("POST", "/api/captions/\(item.id)?name=\(n).1080p.Release.eng.srt", srt) } catch { say("   \(error)") }
                        }
                        await add("First"); await add("Second")
                        Player.shared.open(item)
                        for _ in 0..<200 { await rest(0.1); if let p = Player.shared.lab, p.currentTime().seconds > 0.2, p.timeControlStatus == .playing { break } }
                        await rest(3); await state()
                        guard let v = Player.shared.lab?.currentItem, let g = try? await v.asset.loadMediaSelectionGroup(for: .legible) else { say("   no menu"); continue }
                        v.select(nil, in: g); await rest(0.1); v.select(g.options.last, in: g)
                        await rest(3); await state(); say("LABSHOT page"); await rest(8); say("LABSHOT confirm"); await rest(5)
                        if let s = await Player.shared.labStore(), let c = s.chosen { say("   chosen \(c.name), can delete \(s.canDelete(c))"); await s.delete(c); say("   then \(s.chosen?.name ?? "off"), \(s.list.count) left \(s.problem)") }
                        say("   page \(Player.shared.labDone())"); await rest(4); await state(); say("LABSHOT second"); await rest(3)
                        if let s = await Player.shared.labStore(), let c = s.chosen { await s.delete(c); say("   then \(s.chosen?.name ?? "off"), \(s.list.count) left \(s.problem)") }
                        _ = Player.shared.labDone(); await rest(4); await state()
                        Presenter.top()?.dismiss(animated: false); await rest(3); say("   closed \(!Player.shared.isOpen)")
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
