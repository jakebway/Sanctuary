import SwiftUI

/// Running in the background: proof of whether it worked, and what can help.
struct SettingsView: View {
    @EnvironmentObject private var server: ServerController
    @EnvironmentObject private var lightener: Lightener

    var body: some View {
        SheetPage(title: "Settings") {
            Card {
                Text(headline).font(.heading(22, .title3)).fixedSize(horizontal: false, vertical: true)
                ForEach(server.interruptions.prefix(8)) { stop in
                    VStack(alignment: .leading, spacing: 1) {
                        Text(stop.closed ? "iOS closed it" : "iOS paused it")
                        Text("\(stop.when.formatted(date: .abbreviated, time: .shortened)), for \(stop.length.spoken)")
                            .font(.text(14, .medium, .footnote)).foregroundStyle(Theme.quiet)
                    }
                }
                Text("Sanctuary keeps going when you lock the phone or use other apps. Just don't swipe it away in the app switcher, because that closes it.")
                    .foregroundStyle(Theme.quiet).fixedSize(horizontal: false, vertical: true)
            }
            option("Tell me if it stops", "Sends a notification within a few minutes if iOS closes Sanctuary.",
                   Binding(get: { server.alertEnabled }, set: { server.setAlert($0) }))
            option("Extra protection", "Helps it survive phone calls and long nights. It uses the lowest-power location setting, which iOS keeps awake. Your location is never saved or sent. Choose \u{201C}Always Allow\u{201D} if iOS asks. The location arrow will show.",
                   Binding(get: { server.locationEnabled }, set: { server.locationEnabled = $0 }))
            option("Free up space", "Sanctuary makes a lighter version of your videos that looks the same. This deletes the original once that's done, for good. Videos with several languages or subtitles inside keep theirs."
                   + (lightener.waitsForRoom ? "\n\nThere's too little free space right now to make lighter versions." : ""),
                   $lightener.replaces)
        }
    }

    private var headline: String {
        guard server.isOn, let since = server.since else { return "Turn Sanctuary on to start tracking." }
        let time = Date().timeIntervalSince(since).spoken
        let count = server.interruptions.count
        if count == 0 { return "Running for \(time) without a break" }
        return "On for \(time), interrupted \(count == 1 ? "once" : "\(count) times")"
    }

    private func option(_ title: String, _ text: String, _ value: Binding<Bool>) -> some View {
        Card {
            Toggle(title, isOn: value).font(.text(18, .semibold, .headline))
            Text(text).foregroundStyle(Theme.quiet).fixedSize(horizontal: false, vertical: true)
        }
    }
}

/// A scrolling sheet with its Done button at the bottom, clear of the Duo's camera.
struct SheetPage<Content: View>: View {
    let title: String
    @ViewBuilder var content: Content
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                Text(title).font(.heading(34, .largeTitle))
                content
            }
            .padding(20)
            .frame(maxWidth: 600)
            .frame(maxWidth: .infinity)
        }
        .safeAreaInset(edge: .bottom) {
            BigButton(title: "Done") { dismiss() }
                .padding(.horizontal, 20).padding(.vertical, 10)
                .frame(maxWidth: 600)
                .frame(maxWidth: .infinity)
                .background(.black)
        }
        .font(.text(16))
        .background(Color.black.ignoresSafeArea())
        .preferredColorScheme(.dark)
    }
}
