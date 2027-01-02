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
                    for item in library.items.sorted(by: { $0.file < $1.file }) where item.file.contains("/13") || item.file.contains("/15") {
                        say("LAB \(item.file)")
                        Player.shared.open(item)
                        for _ in 0..<200 { await rest(0.1); if let p = Player.shared.lab, p.currentTime().seconds > 0.2, p.timeControlStatus == .playing { break } }
                        await rest(4); await state(); say("LABSHOT \(item.file)-a"); await rest(4)
                        guard let v = Player.shared.lab?.currentItem, let g = try? await v.asset.loadMediaSelectionGroup(for: .legible), g.options.count > 1 else {
                            var srt = ""
                            for i in stride(from: 0, to: 58, by: 2) { srt += String(format: "%d\n00:00:%02d,000 --> 00:00:%02d,000\nArrived %d to %d\n\n", i / 2 + 1, i, i + 2, i, i + 2) }
                            do { _ = try await Engine.ask("POST", "/api/captions/\(item.id)?name=Movie.eng.srt", srt) } catch { say("   \(error)") }
                            await state(); await Player.shared.labArrive(); await rest(3); await state(); say("LABSHOT \(item.file)-e"); await rest(3)
                            Presenter.top()?.dismiss(animated: false); await rest(3); continue
                        }
                        _ = await v.seek(to: CMTime(seconds: 21, preferredTimescale: 600)); await rest(3); await state(); say("LABSHOT \(item.file)-b"); await rest(3)
                        v.select(g.options[1], in: g); await rest(3); await state(); say("LABSHOT \(item.file)-c"); await rest(3)
                        v.select(nil, in: g); await rest(2); await state()
                        v.select(g.options.last, in: g); await rest(4); await state(); say("LABSHOT \(item.file)-d"); await rest(3)
                        func chain() -> String {
                            UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.flatMap(\.windows).map { w in
                                var t = "[\(type(of: w)) key \(w.isKeyWindow):", c = w.rootViewController
                                while let x = c { t += " \(type(of: x))\(x.isBeingPresented ? " coming" : "")\(x.isBeingDismissed ? " going" : "")"; c = x.presentedViewController }
                                return t + "]"
                            }.joined(separator: " ")
                        }
                        say("   chain \(chain())")
                        await Player.shared.labPick(1); say("   page \(Player.shared.labDone())"); await rest(2); say("LABSHOT \(item.file)-f")
                        for _ in 0..<5 { await rest(2); say("   chain \(chain())"); await state() }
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
