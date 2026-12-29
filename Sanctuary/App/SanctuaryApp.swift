import SwiftUI

@main
struct SanctuaryApp: App {
    @StateObject private var server = ServerController.shared
    @StateObject private var library = LibraryStore.shared
    @StateObject private var maker = SmallCopyMaker.shared
    @Environment(\.scenePhase) private var phase

    init() {
        Font.loadOurs()
        Paths.prepare()
        Ear.lend()
        // Also runs when iOS starts the app quietly in the background, so the server comes back by itself.
        ServerController.shared.restore()
    }

    var body: some Scene {
        WindowGroup {
            HomeView()
                .environmentObject(server)
                .environmentObject(library)
                .environmentObject(maker)
                .tint(Theme.accent)
                .preferredColorScheme(.dark)
                .onOpenURL { library.add([$0], openedFromAnotherApp: true) }
                .onChange(of: phase, initial: true) { _, new in
                    server.foreground = new == .active
                    if new == .active { library.reload(); maker.carryOn() }
                }
        }
    }
}
