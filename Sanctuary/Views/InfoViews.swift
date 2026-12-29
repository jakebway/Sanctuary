import SwiftUI

/// Everything about running in the background, including proof of whether it worked.
struct KeepRunningView: View {
    @EnvironmentObject private var server: ServerController

    var body: some View {
        SheetPage(title: "Keep it running") {
            Card {
                Text(headline).font(.title3.bold()).fixedSize(horizontal: false, vertical: true)
                ForEach(server.interruptions.prefix(8)) { stop in
                    VStack(alignment: .leading, spacing: 1) {
                        Text(stop.closed ? "iOS closed it" : "iOS paused it")
                        Text("\(stop.when.formatted(date: .abbreviated, time: .shortened)), for \(stop.length.spoken)")
                            .font(.footnote).foregroundStyle(Theme.quiet)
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
                Text("Turn on by itself").font(.headline)
                Text("In the Shortcuts app, make an automation for \u{201C}Charger is connected\u{201D}, choose Run Immediately, and add the action \u{201C}Start Sanctuary\u{201D}. If iOS ever closes it, plugging in brings it back.")
                    .foregroundStyle(Theme.quiet).fixedSize(horizontal: false, vertical: true)
                BigButton(title: "Open Shortcuts", icon: "square.stack.3d.up") {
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
            Toggle(title, isOn: value).font(.headline)
            Text(text).foregroundStyle(Theme.quiet).fixedSize(horizontal: false, vertical: true)
        }
    }
}

struct HelpView: View {
    var body: some View {
        SheetPage(title: "Help") {
            answer("What is this?", "Your iPhone becomes a tiny private streaming service. The movies stay on the phone. When you open your web address somewhere else, the phone sends the video over the internet as you watch.")
            answer("It keeps pausing to load", "The phone's own upload speed is the usual limit, so put it on good Wi-Fi if you can.\n\nYou can also make a smaller copy: tap the three dots beside a video, then Make a smaller copy. The website switches to it by itself when the connection is slow. This works for MP4 and MOV videos.\n\nFor more speed, install the free Tailscale app on the device you're watching on and sign in with the same account. The same address then usually connects straight to your iPhone, skipping the shared relay.")
            answer("Which files work?", "MP4 and MOV work best. Most MKV files play too, even with Dolby sound, because the web browser repackages them while you watch. Newer HEVC (H.265) videos need a browser that supports them, such as Safari. AVI and WMV don't play.")
            answer("Captions", "Tap the captions button while watching. Captions built into MKV and MP4 files show up by themselves, unless they're stored as pictures. Turn on Automatic captions there to have them found online for every video, or choose Search online to browse them yourself. You can also add a file and change the size and timing.\n\nOnline captions come from OpenSubtitles through Stremio's free service. Sanctuary sends it the title and a fingerprint of the video file, and nothing else about you or your library.")
            answer("Battery and data", "Keep the iPhone plugged in for long sessions. If it's on cellular, streaming uses your data plan.")
            answer("Is it safe?", "The address is on the public internet, but nothing shows without your password, and guessing is limited. Don't share the password with people you wouldn't hand your movies to. Turning Sanctuary off takes the website down.")
        }
    }

    private func answer(_ title: String, _ text: String) -> some View {
        Card {
            Text(title).font(.headline)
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
                Text(title).font(.largeTitle.bold())
                content
            }
            .padding(20)
            .frame(maxWidth: 600)
            .frame(maxWidth: .infinity)
        }
        .safeAreaInset(edge: .bottom) {
            BigButton(title: "Done", icon: "checkmark") { dismiss() }
                .padding(.horizontal, 20).padding(.vertical, 10)
                .frame(maxWidth: 600)
                .frame(maxWidth: .infinity)
                .background(.black)
        }
        .background(Color.black.ignoresSafeArea())
        .preferredColorScheme(.dark)
    }
}
