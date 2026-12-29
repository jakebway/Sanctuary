import SwiftUI

/// Everything about running in the background, including proof of whether it worked.
struct KeepRunningView: View {
    @EnvironmentObject private var server: ServerController

    var body: some View {
        SheetPage(title: "Keep it running") {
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
            option("Faint hum", "If it still gets paused after hours, try this. It plays a sound almost too quiet to hear instead of silence.",
                   Binding(get: { server.hum }, set: { server.hum = $0 }))
            Card {
                Text("Turn on by itself").font(.text(18, .semibold, .headline))
                Text("In the Shortcuts app, make an automation for \u{201C}Charger is connected\u{201D}, choose Run Immediately, and add the action \u{201C}Start Sanctuary\u{201D}. If iOS ever closes it, plugging in brings it back.")
                    .foregroundStyle(Theme.quiet).fixedSize(horizontal: false, vertical: true)
                BigButton(title: "Open Shortcuts") {
                    if let url = URL(string: "shortcuts://") { UIApplication.shared.open(url) }
                }
            }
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
