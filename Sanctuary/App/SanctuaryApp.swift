import SwiftUI

@main
struct SanctuaryApp: App {
    @StateObject private var server = ServerController.shared
    @StateObject private var library = LibraryStore.shared
    @StateObject private var lightener = Lightener.shared
    @Environment(\.scenePhase) private var phase

    init() {
        Font.loadOurs()
        Paths.prepare()
        Ear.lend()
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
                .task {
                    func rest(_ s: Double) async { try? await Task.sleep(nanoseconds: UInt64(s * 1e9)) }
                    await rest(14)
                    fputs("LAB open\n", stderr)
                    Player.shared.open(library.items[0])
                    await rest(26)
                    fputs("LAB dismiss\n", stderr)
                    Presenter.top()?.dismiss(animated: true)
                    await rest(6)
                    fputs("LAB open now: \(Player.shared.isOpen)\n", stderr)
                    Player.shared.open(library.items[1])
                    await rest(8)
                    fputs("LAB done, open: \(Player.shared.isOpen)\n", stderr)
                }
                .preferredColorScheme(.dark)
                .onOpenURL { library.add([$0], openedFromAnotherApp: true) }
                .onChange(of: phase, initial: true) { _, new in
                    server.foreground = new == .active
                    if new == .active { library.reload() }
                }
        }
    }
}
